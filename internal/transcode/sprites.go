package transcode

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"media-service/internal/db"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/video"
)

// Hover-preview frames (Phase 17): one JPEG sheet of up to SpriteMax frames, SpriteW x SpriteH
// each, SpriteCols per row (fewer when there are fewer frames), and a WebVTT index of it. The
// admin UI computes the same geometry from the frame count alone.
const (
	SpriteW    = 160
	SpriteH    = 90
	SpriteCols = 10
	SpriteMax  = 100
	// spriteMinGap: frames are at least this many seconds apart (short videos get fewer frames).
	spriteMinGap = 2.0
	// spriteMaxSource caps the rendition copied out of storage for the frames.
	spriteMaxSource = 2 << 30
)

// SpritePlan returns how many frames a video of duration seconds gets and their spacing.
func SpritePlan(duration float64) (n int, interval float64) {
	if !(duration > 0) || math.IsInf(duration, 0) {
		return 0, 0
	}
	interval = max(spriteMinGap, duration/SpriteMax)
	n = min(max(int(math.Ceil(duration/interval)), 1), SpriteMax)
	return n, interval
}

// SpriteSheet tiles frames (JPEG files, SpriteW x SpriteH) into one JPEG.
func SpriteSheet(frames []string) ([]byte, error) {
	if len(frames) == 0 || len(frames) > SpriteMax {
		return nil, fmt.Errorf("sprite sheet: %d frames", len(frames))
	}
	cols := min(len(frames), SpriteCols)
	rows := (len(frames) + cols - 1) / cols
	sheet := image.NewRGBA(image.Rect(0, 0, cols*SpriteW, rows*SpriteH))
	for i, path := range frames {
		f, err := os.Open(path) // #nosec G304 -- our own work dir
		if err != nil {
			return nil, fmt.Errorf("open frame: %w", err)
		}
		img, err := jpeg.Decode(f)
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("decode frame %d: %w", i+1, err)
		}
		at := image.Pt((i%cols)*SpriteW, (i/cols)*SpriteH)
		draw.Draw(sheet, image.Rectangle{Min: at, Max: at.Add(image.Pt(SpriteW, SpriteH))}, img, img.Bounds().Min, draw.Src)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, sheet, &jpeg.Options{Quality: 72}); err != nil {
		return nil, fmt.Errorf("encode sheet: %w", err)
	}
	return buf.Bytes(), nil
}

// SpriteVTT is the WebVTT index of a sheet of n frames taken every interval seconds: one cue per
// frame pointing at its tile (media fragment #xywh), the last one ending at duration.
func SpriteVTT(n int, interval, duration float64) []byte {
	var b strings.Builder
	b.WriteString("WEBVTT\n")
	cols := min(n, SpriteCols)
	for i := 0; i < n; i++ {
		start, end := float64(i)*interval, float64(i+1)*interval
		if i == n-1 || end > duration {
			end = max(duration, start+0.001)
		}
		fmt.Fprintf(&b, "\n%s --> %s\nsprite.jpg#xywh=%d,%d,%d,%d\n", vttTime(start), vttTime(end),
			(i%cols)*SpriteW, (i/cols)*SpriteH, SpriteW, SpriteH)
	}
	return []byte(b.String())
}

func vttTime(s float64) string {
	ms := int64(math.Round(s * 1000))
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000)
}

// Segments lists the media segments of an HLS media playlist and their total duration. Only
// plain file names are accepted (no paths, no URLs).
func Segments(playlist io.Reader) (names []string, total float64, err error) {
	sc := bufio.NewScanner(playlist)
	pending := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#EXTINF:"):
			v, _, _ := strings.Cut(strings.TrimPrefix(line, "#EXTINF:"), ",")
			d, err := strconv.ParseFloat(v, 64)
			if err != nil || d <= 0 {
				return nil, 0, fmt.Errorf("bad EXTINF %q", line)
			}
			total += d
			pending = true
		case line == "" || strings.HasPrefix(line, "#"):
		case pending:
			if strings.ContainsAny(line, "/\\:") || strings.Contains(line, "..") {
				return nil, 0, fmt.Errorf("unexpected segment URI %q", line)
			}
			names = append(names, line)
			pending = false
		}
	}
	if err := sc.Err(); err != nil {
		return nil, 0, fmt.Errorf("read playlist: %w", err)
	}
	return names, total, nil
}

// SpritesWorker renders the hover-preview frames of a video version from its smallest ready
// rendition (never the source: it also works for videos whose upload is long gone, the backfill).
// Frames are optional: a failure is logged and never touches the video's state.
type SpritesWorker struct {
	river.WorkerDefaults[queue.SpritesArgs]
	Pool    *pgxpool.Pool
	Store   storage.Storage
	Tools   *Tools
	WorkDir string
	Log     *slog.Logger
}

// Timeout implements river.Worker.
func (w *SpritesWorker) Timeout(*river.Job[queue.SpritesArgs]) time.Duration { return 15 * time.Minute }

// Work implements river.Worker.
func (w *SpritesWorker) Work(ctx context.Context, job *river.Job[queue.SpritesArgs]) error {
	q := db.New(w.Pool)
	id, version := job.Args.VideoID, job.Args.Version
	v, err := q.GetVideo(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errors.New("video no longer exists"))
	}
	if err != nil {
		return err
	}
	if v.DeletedAt != nil || v.Status != string(video.StatusReady) || v.Version != version {
		return nil // deleted, not ready (it is enqueued again when it is) or replaced meanwhile
	}
	if v.SpriteVersion != nil && *v.SpriteVersion == version {
		return nil // done already
	}
	n, err := w.render(ctx, v)
	if err == nil {
		var rows int64
		cnt := int32(n) // #nosec G115 -- n <= SpriteMax
		if rows, err = q.SetVideoSprites(ctx, db.SetVideoSpritesParams{ID: id, Version: &version, Count: &cnt}); err == nil {
			w.Log.Info("sprites ready", "video_id", id, "version", version, "frames", n, "current", rows == 1)
			return nil
		}
	}
	var perm *PermanentError
	if errors.As(err, &perm) || job.Attempt >= job.MaxAttempts {
		w.Log.Warn("sprites failed", "video_id", id, "version", version, "attempt", job.Attempt, "err", truncate(err.Error(), 500))
		return river.JobCancel(err)
	}
	return err
}

// render writes sprite.jpg and thumbs.vtt for v and returns the number of frames.
func (w *SpritesWorker) render(ctx context.Context, v db.Video) (int, error) {
	rs, err := db.New(w.Pool).ListRenditions(ctx, v.ID)
	if err != nil {
		return 0, fmt.Errorf("renditions: %w", err)
	}
	var low *db.Rendition
	for i := range rs {
		if rs[i].Status == renditionReady && (low == nil || rs[i].Height < low.Height) {
			low = &rs[i]
		}
	}
	if low == nil {
		return 0, &PermanentError{Msg: "no ready rendition"}
	}
	pl, err := w.Store.Open(ctx, storage.VersionedRenditionKey(v.ID, v.Version, low.Name, "index.m3u8"))
	if err != nil {
		return 0, fmt.Errorf("open playlist: %w", err)
	}
	segs, total, err := Segments(pl)
	_ = pl.Close()
	if err != nil {
		return 0, &PermanentError{Msg: err.Error()}
	}
	if len(segs) == 0 {
		return 0, &PermanentError{Msg: "empty playlist"}
	}
	if low.SizeBytes != nil && *low.SizeBytes > spriteMaxSource {
		return 0, &PermanentError{Msg: fmt.Sprintf("rendition %s is %d bytes", low.Name, *low.SizeBytes)}
	}
	duration := total
	if v.DurationSeconds != nil && *v.DurationSeconds > 0 {
		duration = *v.DurationSeconds
	}
	n, interval := SpritePlan(duration)
	if n == 0 {
		return 0, &PermanentError{Msg: "unknown duration"}
	}
	work, err := os.MkdirTemp(w.WorkDir, "sprites-*")
	if err != nil {
		return 0, fmt.Errorf("work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	src := filepath.Join(work, "low.mp4")
	keys := []string{storage.VersionedRenditionKey(v.ID, v.Version, low.Name, "init.mp4")}
	for _, s := range segs {
		keys = append(keys, storage.VersionedRenditionKey(v.ID, v.Version, low.Name, s))
	}
	if err := copyKeys(ctx, w.Store, src, keys...); err != nil {
		return 0, err
	}
	frames := filepath.Join(work, "frames")
	if err := os.Mkdir(frames, 0o750); err != nil {
		return 0, fmt.Errorf("frames dir: %w", err)
	}
	if err := w.Tools.SpriteFrames(ctx, src, interval, n, frames); err != nil {
		return 0, err
	}
	got, err := filepath.Glob(filepath.Join(frames, "f*.jpg"))
	if err != nil || len(got) == 0 {
		return 0, &PermanentError{Msg: "ffmpeg wrote no frames"}
	}
	if len(got) > n {
		got = got[:n]
	}
	sheet, err := SpriteSheet(got) // Glob sorts: f001, f002, …
	if err != nil {
		return 0, err
	}
	if err := w.Store.Put(ctx, storage.SpritesKey(v.ID, v.Version, "sprite.jpg"), bytes.NewReader(sheet)); err != nil {
		return 0, fmt.Errorf("store sheet: %w", err)
	}
	if err := w.Store.Put(ctx, storage.SpritesKey(v.ID, v.Version, "thumbs.vtt"), bytes.NewReader(SpriteVTT(len(got), interval, duration))); err != nil {
		return 0, fmt.Errorf("store index: %w", err)
	}
	return len(got), nil
}

// copyKeys concatenates storage objects into the local file dst (init segment + fragments make
// one playable fMP4 file).
func copyKeys(ctx context.Context, store storage.Storage, dst string, keys ...string) error {
	f, err := os.Create(dst) // #nosec G304 -- our own work dir
	if err != nil {
		return fmt.Errorf("create %s: %w", dst, err)
	}
	defer func() { _ = f.Close() }()
	for _, k := range keys {
		r, err := store.Open(ctx, k)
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
