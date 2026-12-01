package transcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"media-service/internal/db"
	"media-service/internal/fetch"
	"media-service/internal/logx"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/video"
)

// Jobs of the Kinescope-compatible uploader (contract §11): downloads from X-Video-URL and the
// encode of a replacement file (X-Replace-Video-ID).

// ReplaceEnqueuer schedules a replacement encode inside the caller's transaction.
type ReplaceEnqueuer interface {
	EnqueueReplace(ctx context.Context, tx pgx.Tx, videoID string, version int32) error
}

// ImportWorker downloads the source of a compat upload from its URL into the upload key and
// then continues exactly like a finished upload (or a replacement).
type ImportWorker struct {
	river.WorkerDefaults[queue.URLImportArgs]
	Pool     *pgxpool.Pool
	Videos   *video.Service
	Tracks   *tracks.Service
	Store    storage.Storage
	Fetch    *fetch.Fetcher
	Jobs     ReplaceEnqueuer
	MaxBytes int64 // global cap per file
	Log      *slog.Logger
}

// Timeout implements river.Worker (large files over slow links).
func (w *ImportWorker) Timeout(*river.Job[queue.URLImportArgs]) time.Duration { return 6 * time.Hour }

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// Work implements river.Worker.
func (w *ImportWorker) Work(ctx context.Context, job *river.Job[queue.URLImportArgs]) error {
	q := db.New(w.Pool)
	up, err := q.GetCompatUpload(ctx, job.Args.UploadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errors.New("upload no longer exists"))
	}
	if err != nil {
		return err
	}
	if up.CompletedAt != nil || up.SourceUrl == nil {
		return nil
	}
	log := w.Log.With("job_id", job.ID, "video_id", up.VideoID, "upload_id", up.ID, "attempt", job.Attempt)
	ctx = logx.With(ctx, log)
	t, err := q.GetTenant(ctx, up.TenantID)
	if err != nil {
		return err
	}
	maxBytes := min(t.MaxUploadBytes, w.MaxBytes)
	key := storage.UploadKey(up.VideoID)
	fail := func(cause error) error {
		bg := context.WithoutCancel(ctx)
		_ = w.Store.Delete(bg, key)
		msg := "download from URL failed: " + truncate(cause.Error(), 300)
		log.Warn("url import failed", "err", cause)
		if up.Replace {
			if err := w.Tracks.AbortReplace(bg, up.VideoID, w.replaceVersion(bg, q, up.VideoID), msg); err != nil {
				return err
			}
		} else if _, err := w.Videos.Fail(bg, up.VideoID, msg); err != nil && !errors.Is(err, video.ErrInvalidTransition) {
			return err
		}
		return river.JobCancel(cause)
	}
	rc, _, err := w.Fetch.Open(ctx, *up.SourceUrl, maxBytes)
	if err != nil {
		if fetch.Permanent(err) || job.Attempt >= job.MaxAttempts {
			return fail(err)
		}
		return err
	}
	cr := &countingReader{r: rc}
	err = w.Store.Put(ctx, key, cr)
	_ = rc.Close()
	if err != nil {
		if errors.Is(err, fetch.ErrTooLarge) || job.Attempt >= job.MaxAttempts {
			return fail(err)
		}
		return err
	}
	if cr.n == 0 {
		return fail(errors.New("the URL returned an empty file"))
	}
	if up.Replace {
		version := w.replaceVersion(ctx, q, up.VideoID)
		err = pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
			qt := q.WithTx(tx)
			if err := qt.SetReplacementStatus(ctx, db.SetReplacementStatusParams{VideoID: up.VideoID, Status: "processing"}); err != nil {
				return err
			}
			if err := qt.CompleteCompatUpload(ctx, up.ID); err != nil {
				return err
			}
			return w.Jobs.EnqueueReplace(ctx, tx, up.VideoID, version)
		})
		return err
	}
	if _, err := w.Videos.BeginUpload(ctx, up.TenantID, up.VideoID, cr.n); err != nil && !errors.Is(err, video.ErrUploadStarted) {
		return fail(err)
	}
	if _, err := w.Videos.CompleteUpload(ctx, up.VideoID, cr.n); err != nil {
		return err
	}
	log.Info("url import finished", "bytes", cr.n)
	return q.CompleteCompatUpload(ctx, up.ID)
}

func (w *ImportWorker) replaceVersion(ctx context.Context, q *db.Queries, videoID string) int32 {
	r, err := q.GetReplacement(ctx, videoID)
	if err != nil {
		return 0
	}
	return r.Version
}

// ReplaceWorker encodes a replacement file into the v<version>/ rendition directories while the
// current version keeps playing, then switches the video over (tracks.FinishReplace). The new
// version carries its audio inside the video renditions (like videos processed before separate
// audio renditions existed).
type ReplaceWorker struct {
	river.WorkerDefaults[queue.ReplaceArgs]
	Pool     *pgxpool.Pool
	Tracks   *tracks.Service
	Store    storage.Storage
	Tools    *Tools
	WorkDir  string
	Timeouts TimeoutPolicy
	Log      *slog.Logger
}

// Timeout implements river.Worker.
func (w *ReplaceWorker) Timeout(*river.Job[queue.ReplaceArgs]) time.Duration { return w.Timeouts.Max }

// Work implements river.Worker.
func (w *ReplaceWorker) Work(ctx context.Context, job *river.Job[queue.ReplaceArgs]) error {
	id, version := job.Args.VideoID, job.Args.Version
	log := w.Log.With("job_id", job.ID, "job_kind", job.Kind, "video_id", id, "version", version, "attempt", job.Attempt)
	ctx = logx.With(ctx, log)
	release, ok, err := db.TryAdvisoryLock(ctx, w.Pool, "transcode:"+id)
	if err != nil {
		return err
	}
	if !ok {
		return river.JobSnooze(lockRetryDelay)
	}
	defer release()
	q := db.New(w.Pool)
	if r, err := q.GetReplacement(ctx, id); err != nil || r.Version != version || r.Status != "processing" {
		return river.JobCancel(errors.New("replacement is no longer pending"))
	}
	err = w.process(ctx, q, id, version)
	if err == nil {
		log.Info("replacement live")
		return nil
	}
	bg := context.WithoutCancel(ctx)
	if errors.Is(err, video.ErrDeleted) {
		return river.JobCancel(err)
	}
	if IsInvalidInput(err) || job.Attempt >= job.MaxAttempts {
		log.Warn("replacement failed", "err", err)
		if aerr := w.Tracks.AbortReplace(bg, id, version, "replacement failed: "+truncate(err.Error(), 300)); aerr != nil {
			return aerr
		}
		return river.JobCancel(err)
	}
	return err
}

func (w *ReplaceWorker) process(ctx context.Context, q *db.Queries, id string, version int32) error {
	v, err := q.GetVideo(ctx, id)
	if err != nil {
		return err
	}
	if v.DeletedAt != nil {
		return video.ErrDeleted
	}
	t, err := q.GetTenant(ctx, v.TenantID)
	if err != nil {
		return err
	}
	src, err := w.Store.PathFor(storage.UploadKey(id))
	if err != nil {
		return err
	}
	if ok, err := w.Store.Exists(ctx, storage.UploadKey(id)); err != nil {
		return err
	} else if !ok {
		return invalid("replacement file is missing")
	}
	pctx, pcancel := context.WithTimeout(ctx, probeTimeout)
	pr, err := w.Tools.Probe(pctx, src)
	pcancel()
	if err != nil {
		return err
	}
	if err := Validate(pr, time.Duration(t.MaxDurationSeconds)*time.Second); err != nil {
		return err
	}
	plans := PlanLadder(pr.Width, pr.Height)
	deadline := w.Timeouts.For(pr.Duration, len(plans))
	ctx, cancel := context.WithTimeoutCause(ctx, deadline, fmt.Errorf("replacement exceeded its %s deadline", deadline))
	defer cancel()
	work, err := os.MkdirTemp(w.WorkDir, "replace-"+id+"-")
	if err != nil {
		return fmt.Errorf("work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	ov := overlayFor(ctx, w.Store, t)
	var out []tracks.ReplacedRendition
	for _, p := range plans {
		dir := filepath.Join(work, p.Name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("rendition dir: %w", err)
		}
		if err := w.Tools.Transcode(ctx, src, p, pr.HasAudio, dir, ov); err != nil {
			return err
		}
		st, err := InspectRendition(dir, pr.HasAudio)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", p.Name, err)
		}
		for _, f := range st.Files {
			if err := putFile(ctx, w.Store, filepath.Join(dir, f), storage.VersionedRenditionKey(id, version, p.Name, f)); err != nil {
				return err
			}
		}
		out = append(out, tracks.ReplacedRendition{Name: p.Name, Width: int32(p.Width), Height: int32(p.Height), // #nosec G115 -- bounded by Validate
			BitrateBps: int32(st.PeakBitrate), Codecs: st.Codecs, SizeBytes: st.TotalBytes}) // #nosec G115
		logx.From(ctx).Info("replacement rendition ready", "rendition", p.Name)
	}
	meta, _ := marshalProbe(pr)
	return w.Tracks.FinishReplace(ctx, id, version, out, tracks.ReplacedSource{Duration: pr.Duration,
		Width: int32(pr.Width), Height: int32(pr.Height), Metadata: meta}) // #nosec G115 -- bounded by Validate
}
