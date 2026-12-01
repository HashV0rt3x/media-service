package transcode

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"media-service/internal/db"
	"media-service/internal/fetch"
	"media-service/internal/queue"
	"media-service/internal/storage"
)

// Poster sources (posters.source).
const (
	PosterSourceFrame = "frame" // a frame of the video at from_time (compat "create poster by time")
	PosterSourceURL   = "url"   // an image downloaded from source_url (compat /v2/poster)
)

// PermanentError marks a failure that retrying cannot fix (bad input).
type PermanentError struct{ Msg string }

func (e *PermanentError) Error() string { return e.Msg }

// PosterWorker renders extra posters into videos/<id>/posters/<poster>.jpg.
type PosterWorker struct {
	river.WorkerDefaults[queue.PosterArgs]
	Pool    *pgxpool.Pool
	Store   storage.Storage
	Tools   *Tools
	Images  *fetch.Fetcher // URL posters
	WorkDir string
	Log     *slog.Logger
}

// Timeout implements river.Worker.
func (w *PosterWorker) Timeout(*river.Job[queue.PosterArgs]) time.Duration { return 2 * time.Minute }

// Work implements river.Worker.
func (w *PosterWorker) Work(ctx context.Context, job *river.Job[queue.PosterArgs]) error {
	q := db.New(w.Pool)
	p, err := q.GetPoster(ctx, job.Args.PosterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errors.New("poster no longer exists"))
	}
	if err != nil {
		return err
	}
	if p.Status != "processing" {
		return nil
	}
	var data []byte
	switch p.Source {
	case PosterSourceFrame:
		data, err = w.frame(ctx, q, p)
	case PosterSourceURL:
		if w.Images == nil || p.SourceUrl == nil {
			err = &PermanentError{Msg: "image download is not configured"}
		} else if data, err = w.Images.ImageJPEG(ctx, *p.SourceUrl); err != nil && fetch.Permanent(err) {
			err = &PermanentError{Msg: "poster image: " + err.Error()}
		}
	default:
		err = &PermanentError{Msg: "unknown poster source " + p.Source}
	}
	if err == nil {
		key := storage.ExtraPosterKey(p.VideoID, p.ID)
		if err = w.Store.Put(ctx, key, bytes.NewReader(data)); err == nil {
			return q.FinishPoster(ctx, db.FinishPosterParams{ID: p.ID, StorageKey: &key})
		}
	}
	var perm *PermanentError
	if errors.As(err, &perm) || job.Attempt >= job.MaxAttempts {
		msg := truncate(err.Error(), 500)
		if ferr := q.FailPoster(ctx, db.FailPosterParams{ID: p.ID, FailureReason: &msg}); ferr != nil {
			return ferr
		}
		w.Log.Warn("poster failed", "poster_id", p.ID, "video_id", p.VideoID, "err", msg)
		return river.JobCancel(err)
	}
	return err
}

// frame extracts the frame at p.FromTime from the best ready rendition. Only the segment that
// contains the time is copied out of storage (init.mp4 + one fMP4 segment), never the source.
func (w *PosterWorker) frame(ctx context.Context, q *db.Queries, p db.Poster) ([]byte, error) {
	v, err := q.GetVideo(ctx, p.VideoID)
	if err != nil {
		return nil, fmt.Errorf("video: %w", err)
	}
	if v.DurationSeconds != nil && p.FromTime >= *v.DurationSeconds {
		return nil, &PermanentError{Msg: fmt.Sprintf("from_time %.3f is beyond the video duration (%.3f s)", p.FromTime, *v.DurationSeconds)}
	}
	rs, err := q.ListRenditions(ctx, v.ID)
	if err != nil {
		return nil, fmt.Errorf("renditions: %w", err)
	}
	var best *db.Rendition
	for i := range rs {
		if rs[i].Status == renditionReady && (best == nil || rs[i].Height > best.Height) {
			best = &rs[i]
		}
	}
	if best == nil {
		return nil, errors.New("no ready rendition yet")
	}
	pl, err := w.Store.Open(ctx, storage.VersionedRenditionKey(v.ID, v.Version, best.Name, "index.m3u8"))
	if err != nil {
		return nil, fmt.Errorf("open playlist: %w", err)
	}
	seg, start, err := SegmentAt(pl, p.FromTime)
	_ = pl.Close()
	if err != nil {
		return nil, &PermanentError{Msg: err.Error()}
	}
	work, err := os.MkdirTemp(w.WorkDir, "poster-*")
	if err != nil {
		return nil, fmt.Errorf("work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	src := filepath.Join(work, "frag.mp4")
	if err := w.concat(ctx, src, storage.VersionedRenditionKey(v.ID, v.Version, best.Name, "init.mp4"), storage.VersionedRenditionKey(v.ID, v.Version, best.Name, seg)); err != nil {
		return nil, err
	}
	out := filepath.Join(work, "poster.jpg")
	width, height := int(best.Width)&^1, int(best.Height)&^1
	if err := w.Tools.Poster(ctx, src, p.FromTime-start, width, height, out); err != nil {
		return nil, err
	}
	return os.ReadFile(out) // #nosec G304 -- our own work dir
}

func (w *PosterWorker) concat(ctx context.Context, dst string, keys ...string) error {
	f, err := os.Create(dst) // #nosec G304 -- our own work dir
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	defer func() { _ = f.Close() }()
	for _, k := range keys {
		r, err := w.Store.Open(ctx, k)
		if err != nil {
			return fmt.Errorf("open %s: %w", k, err)
		}
		_, err = io.Copy(f, r)
		_ = r.Close()
		if err != nil {
			return fmt.Errorf("copy %s: %w", k, err)
		}
	}
	return f.Close()
}

// SegmentAt returns the media segment of an HLS media playlist that contains second t, and the
// segment's start time. Only plain file names are accepted (no paths, no URLs).
func SegmentAt(playlist io.Reader, t float64) (name string, start float64, err error) {
	sc := bufio.NewScanner(playlist)
	var dur, pos float64
	pending := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#EXTINF:"):
			v := strings.TrimPrefix(line, "#EXTINF:")
			v, _, _ = strings.Cut(v, ",")
			if dur, err = strconv.ParseFloat(v, 64); err != nil || dur <= 0 {
				return "", 0, fmt.Errorf("bad EXTINF %q", line)
			}
			pending = true
		case line == "" || strings.HasPrefix(line, "#"):
		case pending:
			if strings.ContainsAny(line, "/\\:") || strings.Contains(line, "..") {
				return "", 0, fmt.Errorf("unexpected segment URI %q", line)
			}
			if t < pos+dur {
				return line, pos, nil
			}
			pos += dur
			pending = false
		}
	}
	if err := sc.Err(); err != nil {
		return "", 0, fmt.Errorf("read playlist: %w", err)
	}
	return "", 0, fmt.Errorf("from_time %.3f is beyond the video duration (%.3f s)", t, pos)
}
