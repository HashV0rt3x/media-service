package transcode

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/video"
)

// Rendition statuses.
const (
	renditionPending    = "pending"
	renditionProcessing = "processing"
	renditionReady      = "ready"
	renditionFailed     = "failed"
)

// Observer receives job measurements (implemented by the metrics package; may be nil).
type Observer interface {
	RenditionDone(name string, d time.Duration)
	JobDone(outcome string, d time.Duration)
}

// TranscodeWorker turns an uploaded source into HLS renditions, publishing the lowest
// rendition first ("fast publish"). It is safe to re-run: finished renditions are skipped.
type TranscodeWorker struct {
	river.WorkerDefaults[queue.TranscodeArgs]
	Pool     *pgxpool.Pool // for the per-video advisory lock
	Videos   *video.Service
	Store    storage.Storage
	Tools    *Tools
	WorkDir  string
	Timeouts TimeoutPolicy
	Log      *slog.Logger
	Observer Observer
}

// Timeout implements river.Worker: River's hard limit is the policy maximum; the real,
// duration-based deadline is applied inside Work once the source has been probed.
func (w *TranscodeWorker) Timeout(*river.Job[queue.TranscodeArgs]) time.Duration {
	return w.Timeouts.Max
}

// lockRetryDelay is how long a job waits when another worker holds the video's lock.
const lockRetryDelay = time.Minute

// probeTimeout bounds ffprobe on hostile input.
const probeTimeout = 2 * time.Minute

// Work implements river.Worker.
func (w *TranscodeWorker) Work(ctx context.Context, job *river.Job[queue.TranscodeArgs]) error {
	id := job.Args.VideoID
	log := w.Log.With("job_id", job.ID, "job_kind", job.Kind, "video_id", id, "attempt", job.Attempt)
	ctx = logx.With(ctx, log)
	start := time.Now()

	// At most one transcode per video at a time, even if River ever runs a duplicate (e.g. a
	// job rescued while its original worker is alive but partitioned). Session-level lock: if
	// this process dies, its connection closes and Postgres releases the lock.
	release, ok, err := db.TryAdvisoryLock(ctx, w.Pool, "transcode:"+id)
	if err != nil {
		return err
	}
	if !ok {
		log.Warn("another worker is transcoding this video; snoozing", "retry_in", lockRetryDelay.String())
		return river.JobSnooze(lockRetryDelay)
	}
	defer release()

	log.Info("transcode started")
	err = w.process(ctx, id)
	bg := context.WithoutCancel(ctx)
	outcome := "retry"
	defer func() {
		if w.Observer != nil {
			w.Observer.JobDone(outcome, time.Since(start))
		}
	}()
	switch {
	case errors.Is(err, errAlreadyDone):
		outcome = "duplicate"
		log.Info("video already fully transcoded; nothing to do")
		return nil
	case err == nil:
		outcome = "success"
		log.Info("transcode finished", "duration", time.Since(start).String())
		return nil
	case errors.Is(err, video.ErrDeleted), errors.Is(err, video.ErrNotFound):
		outcome = "deleted"
		log.Info("video deleted; dropping job")
		if derr := w.Store.DeletePrefix(bg, storage.VideoPrefix(id)); derr != nil {
			log.Warn("cleanup after delete", "err", derr)
		}
		return nil
	case IsInvalidInput(err):
		outcome = "invalid_input"
		log.Warn("rejecting invalid upload", "err", err)
		if _, ferr := w.Videos.Fail(bg, id, err.Error()); ferr != nil && !errors.Is(ferr, video.ErrInvalidTransition) {
			return fmt.Errorf("mark failed: %w", ferr)
		}
		return river.JobCancel(err)
	case errors.Is(err, video.ErrInvalidTransition):
		outcome = "invalid_state"
		log.Warn("video not in a transcodable state; dropping job", "err", err)
		return river.JobCancel(err)
	}
	log.Error("transcode attempt failed", "err", err, "max_attempts", job.MaxAttempts)
	if job.Attempt >= job.MaxAttempts {
		outcome = "failed"
		w.giveUp(bg, id, err)
	}
	return err
}

// errAlreadyDone: a duplicate job for a video that is already fully transcoded.
var errAlreadyDone = errors.New("already transcoded")

func (w *TranscodeWorker) process(ctx context.Context, id string) error {
	if cur, err := w.Videos.GetAny(ctx, id); err == nil && cur.DeletedAt == nil &&
		cur.Status == string(video.StatusReady) && !cur.Partial {
		return errAlreadyDone
	}
	v, err := w.Videos.StartProcessing(ctx, id)
	if err != nil {
		return err
	}
	t, err := w.Videos.Tenant(ctx, v.TenantID)
	if err != nil {
		return fmt.Errorf("load tenant: %w", err)
	}
	src, err := w.Store.PathFor(storage.UploadKey(id))
	if err != nil {
		return err
	}
	if ok, err := w.Store.Exists(ctx, storage.UploadKey(id)); err != nil {
		return err
	} else if !ok {
		return invalid("source file is missing")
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
	meta, _ := marshalProbe(pr)
	if err := w.Videos.SetSourceInfo(ctx, id, pr.Duration, int32(pr.Width), int32(pr.Height), meta); err != nil { // #nosec G115 -- bounded by Validate
		return fmt.Errorf("save source info: %w", err)
	}

	plans := PlanLadder(pr.Width, pr.Height)
	deadline := w.Timeouts.For(pr.Duration, len(plans))
	ctx, cancel := context.WithTimeoutCause(ctx, deadline, fmt.Errorf("transcode exceeded its %s deadline", deadline))
	defer cancel()
	logx.From(ctx).Info("transcode plan", "renditions", len(plans), "source_seconds", pr.Duration, "deadline", deadline.String())

	existing, err := w.Videos.Renditions(ctx, id)
	if err != nil {
		return fmt.Errorf("list renditions: %w", err)
	}
	done := map[string]bool{}
	for _, r := range existing {
		if r.Status == renditionReady {
			done[r.Name] = true
		}
	}
	for _, p := range plans {
		if done[p.Name] {
			continue
		}
		if _, err := w.Videos.UpsertRendition(ctx, db.UpsertRenditionParams{
			VideoID: id, Name: p.Name, Width: int32(p.Width), Height: int32(p.Height), // #nosec G115
			BitrateBps: int32(p.VideoBitrate + p.AudioBitrate), Status: renditionPending, // #nosec G115
		}); err != nil {
			return fmt.Errorf("upsert rendition: %w", err)
		}
	}

	work, err := os.MkdirTemp(w.WorkDir, "transcode-"+id+"-")
	if err != nil {
		return fmt.Errorf("work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(work) }()

	if !v.HasPoster {
		if err := w.poster(ctx, id, src, pr, plans, work); err != nil {
			if ctx.Err() != nil {
				return err
			}
			logx.From(ctx).Warn("poster failed (continuing)", "err", err)
		}
	}

	ov := w.overlay(ctx, t)
	for i, p := range plans {
		if done[p.Name] {
			continue
		}
		if err := w.rendition(ctx, id, src, p, pr.HasAudio, work, ov); err != nil {
			return err
		}
		if i == 0 && len(plans) > 1 {
			cur, err := w.Videos.GetAny(ctx, id)
			if err != nil {
				return err
			}
			if cur.Status == string(video.StatusProcessing) {
				if _, err := w.Videos.Publish(ctx, id, true); err != nil {
					return fmt.Errorf("fast publish: %w", err)
				}
				logx.From(ctx).Info("fast publish: video playable", "rendition", p.Name)
			}
		}
	}
	cur, err := w.Videos.GetAny(ctx, id)
	if err != nil {
		return err
	}
	if cur.Status == string(video.StatusProcessing) || cur.Partial {
		if _, err := w.Videos.Publish(ctx, id, false); err != nil {
			return fmt.Errorf("publish: %w", err)
		}
	}
	return nil
}

// overlay returns the tenant's burned-in logo, if configured and present.
func (w *TranscodeWorker) overlay(ctx context.Context, t db.Tenant) *Overlay {
	if t.BurninLogoKey == nil {
		return nil
	}
	ok, err := w.Store.Exists(ctx, *t.BurninLogoKey)
	path, perr := w.Store.PathFor(*t.BurninLogoKey)
	if err != nil || perr != nil || !ok {
		logx.From(ctx).Warn("tenant watermark logo missing; transcoding without it", "key", *t.BurninLogoKey)
		return nil
	}
	return &Overlay{Path: path, Position: t.BurninPosition, Opacity: float64(t.BurninOpacity), Scale: float64(t.BurninScale)}
}

func (w *TranscodeWorker) rendition(ctx context.Context, id, src string, p Plan, hasAudio bool, work string, ov *Overlay) error {
	start := time.Now()
	setFailed := func(err error) error {
		msg := err.Error()
		if len(msg) > 1000 {
			msg = msg[:1000]
		}
		_ = w.Videos.SetRenditionStatus(context.WithoutCancel(ctx), db.SetRenditionStatusParams{
			VideoID: id, Name: p.Name, Status: renditionFailed, Error: &msg,
		})
		return err
	}
	if err := w.Videos.SetRenditionStatus(ctx, db.SetRenditionStatusParams{VideoID: id, Name: p.Name, Status: renditionProcessing}); err != nil {
		return fmt.Errorf("set rendition status: %w", err)
	}
	dir := filepath.Join(work, p.Name)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("rendition dir: %w", err)
	}
	if err := w.Tools.Transcode(ctx, src, p, hasAudio, dir, ov); err != nil {
		return setFailed(err)
	}
	st, err := InspectRendition(dir, hasAudio)
	if err != nil {
		return setFailed(fmt.Errorf("inspect %s: %w", p.Name, err))
	}
	// Segments first, playlist last: a published playlist never references a missing file.
	for _, f := range st.Files {
		if err := w.putFile(ctx, filepath.Join(dir, f), storage.RenditionKey(id, p.Name, f)); err != nil {
			return setFailed(err)
		}
	}
	if err := w.Videos.FinishRendition(ctx, db.FinishRenditionParams{
		VideoID: id, Name: p.Name, BitrateBps: int32(st.PeakBitrate), Codecs: st.Codecs, SizeBytes: &st.TotalBytes, // #nosec G115
	}); err != nil {
		return fmt.Errorf("finish rendition: %w", err)
	}
	if err := w.writeMaster(ctx, id); err != nil {
		return err
	}
	if w.Observer != nil {
		w.Observer.RenditionDone(p.Name, time.Since(start))
	}
	logx.From(ctx).Info("rendition ready", "rendition", p.Name, "width", p.Width, "height", p.Height,
		"segments", st.SegmentCount, "bytes", st.TotalBytes, "peak_bps", st.PeakBitrate, "codecs", st.Codecs,
		"duration", time.Since(start).String())
	return nil
}

func (w *TranscodeWorker) putFile(ctx context.Context, path, key string) error {
	f, err := os.Open(path) // #nosec G304 -- our own work dir
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	if err := w.Store.Put(ctx, key, f); err != nil {
		return fmt.Errorf("store %s: %w", key, err)
	}
	return nil
}

// writeMaster (re)writes the master playlist from the renditions that are ready.
func (w *TranscodeWorker) writeMaster(ctx context.Context, id string) error {
	rs, err := w.Videos.Renditions(ctx, id)
	if err != nil {
		return fmt.Errorf("list renditions: %w", err)
	}
	var vs []Variant
	for _, r := range rs {
		if r.Status == renditionReady {
			vs = append(vs, Variant{Name: r.Name, Width: int(r.Width), Height: int(r.Height), Bandwidth: int(r.BitrateBps), Codecs: r.Codecs})
		}
	}
	if len(vs) == 0 {
		return errors.New("no ready renditions for master playlist")
	}
	if err := w.Store.Put(ctx, storage.MasterPlaylistKey(id), strings.NewReader(string(MasterPlaylist(vs)))); err != nil {
		return fmt.Errorf("store master playlist: %w", err)
	}
	return nil
}

func (w *TranscodeWorker) poster(ctx context.Context, id, src string, pr ProbeResult, plans []Plan, work string) error {
	p := plans[0]
	for _, pl := range plans {
		if pl.Short <= 720 {
			p = pl
		}
	}
	at := min(2.0, pr.Duration/3)
	out := filepath.Join(work, "poster.jpg")
	if err := w.Tools.Poster(ctx, src, at, p.Width, p.Height, out); err != nil {
		return err
	}
	if err := w.putFile(ctx, out, storage.PosterKey(id)); err != nil {
		return err
	}
	return w.Videos.SetPoster(ctx, id)
}

// giveUp runs after the last attempt failed. A partially published video keeps the renditions
// it has (viewers can still watch); otherwise the video is marked failed.
func (w *TranscodeWorker) giveUp(ctx context.Context, id string, cause error) {
	log := logx.From(ctx)
	cur, err := w.Videos.GetAny(ctx, id)
	if err != nil {
		log.Error("give up: load video", "err", err)
		return
	}
	if cur.Status == string(video.StatusReady) && cur.Partial {
		rs, _ := w.Videos.Renditions(ctx, id)
		for _, r := range rs {
			if r.Status != renditionReady {
				msg := "gave up: " + truncate(cause.Error(), 500)
				_ = w.Videos.SetRenditionStatus(ctx, db.SetRenditionStatusParams{VideoID: id, Name: r.Name, Status: renditionFailed, Error: &msg})
			}
		}
		if _, err := w.Videos.Publish(ctx, id, false); err != nil {
			log.Error("give up: finalize partial video", "err", err)
		}
		log.Warn("finalized with available renditions only", "cause", cause)
		return
	}
	if _, err := w.Videos.Fail(ctx, id, "transcoding failed: "+truncate(cause.Error(), 900)); err != nil {
		log.Error("give up: mark failed", "err", err)
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// PurgeWorker deletes all media of a deleted video.
type PurgeWorker struct {
	river.WorkerDefaults[queue.PurgeArgs]
	Store storage.Storage
	Log   *slog.Logger
}

// Work implements river.Worker.
func (w *PurgeWorker) Work(ctx context.Context, job *river.Job[queue.PurgeArgs]) error {
	id := job.Args.VideoID
	for _, k := range []string{storage.UploadKey(id), storage.UploadKey(id) + ".info"} {
		if err := w.Store.Delete(ctx, k); err != nil {
			return err
		}
	}
	if err := w.Store.DeletePrefix(ctx, storage.VideoPrefix(id)); err != nil {
		return err
	}
	w.Log.Info("video media purged", "job_id", job.ID, "video_id", id)
	return nil
}

// FailedSourceRetention is how long the source of a failed video is kept (for support/debugging).
const FailedSourceRetention = 7 * 24 * time.Hour

// MaintenanceWorker completes uploads whose finish hook failed, expires abandoned ones and
// deletes the source files of videos that failed more than FailedSourceRetention ago.
type MaintenanceWorker struct {
	river.WorkerDefaults[queue.MaintenanceArgs]
	Videos        *video.Service
	Store         storage.Storage
	IncompleteTTL time.Duration
	Log           *slog.Logger
	Now           func() time.Time
}

// Work implements river.Worker.
func (w *MaintenanceWorker) Work(ctx context.Context, job *river.Job[queue.MaintenanceArgs]) error {
	now := time.Now()
	if w.Now != nil {
		now = w.Now()
	}
	log := w.Log.With("job_id", job.ID, "job_kind", job.Kind)
	stuck, err := w.Videos.StuckUploads(ctx, now.Add(-5*time.Minute))
	if err != nil {
		return err
	}
	for _, v := range stuck {
		size, err := w.Store.Size(ctx, storage.UploadKey(v.ID))
		if err != nil || v.UploadSizeBytes == nil || size != *v.UploadSizeBytes {
			continue
		}
		if _, err := w.Videos.CompleteUpload(ctx, v.ID, size); err != nil {
			log.Warn("complete stuck upload", "video_id", v.ID, "err", err)
			continue
		}
		log.Info("completed stuck upload", "video_id", v.ID)
	}
	stale, err := w.Videos.StaleUploads(ctx, now.Add(-w.IncompleteTTL))
	if err != nil {
		return err
	}
	for _, v := range stale {
		if _, err := w.Videos.Fail(ctx, v.ID, "upload was not completed in time"); err != nil {
			log.Warn("expire upload", "video_id", v.ID, "err", err)
			continue
		}
		_ = w.Store.Delete(ctx, storage.UploadKey(v.ID))
		_ = w.Store.Delete(ctx, storage.UploadKey(v.ID)+".info")
		log.Info("expired abandoned upload", "video_id", v.ID)
	}
	failed, err := w.Videos.FailedUnpurged(ctx, now.Add(-FailedSourceRetention))
	if err != nil {
		return err
	}
	for _, v := range failed {
		if err := w.Store.Delete(ctx, storage.UploadKey(v.ID)); err != nil {
			log.Warn("purge failed source", "video_id", v.ID, "err", err)
			continue
		}
		_ = w.Store.Delete(ctx, storage.UploadKey(v.ID)+".info")
		if err := w.Videos.MarkSourcePurged(ctx, v.ID); err != nil {
			return err
		}
		log.Info("purged source of failed video", "video_id", v.ID)
	}
	return nil
}
