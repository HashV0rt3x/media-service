package transcode

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"media-service/internal/db"
	"media-service/internal/lang"
	"media-service/internal/logx"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/subtitle"
	"media-service/internal/tracks"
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
	Tracks   *tracks.Service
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
	// Audio layout: a video without any finished rendition is packaged with separate audio
	// renditions; a re-run of an old, partially published video keeps its muxed audio.
	demuxed := v.AudioLayout == "demuxed"
	if !demuxed && len(done) == 0 {
		if err := w.Videos.SetAudioLayout(ctx, id, "demuxed"); err != nil {
			return fmt.Errorf("set audio layout: %w", err)
		}
		demuxed = true
	}
	audioJobs := 0
	if demuxed {
		audioJobs = (len(pr.AudioStreams) + 2) / 3 // audio encodes are cheap: one budget unit per 3
	}
	deadline := w.Timeouts.For(pr.Duration, len(plans)+audioJobs)
	ctx, cancel := context.WithTimeoutCause(ctx, deadline, fmt.Errorf("transcode exceeded its %s deadline", deadline))
	defer cancel()
	logx.From(ctx).Info("transcode plan", "renditions", len(plans), "audio_streams", len(pr.AudioStreams),
		"subtitle_streams", len(pr.SubtitleStreams), "demuxed_audio", demuxed, "source_seconds", pr.Duration, "deadline", deadline.String())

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

	// Subtitles inside the source, and subtitles uploaded before the duration was known.
	if err := w.subtitleStreams(ctx, v, src, pr, work); err != nil {
		return err
	}
	if err := w.Tracks.PublishPending(ctx, id); err != nil {
		return fmt.Errorf("publish subtitles: %w", err)
	}
	// Every audio stream once, before the first video rendition (fast publish includes audio).
	if demuxed && len(pr.AudioStreams) > 0 {
		if err := w.audioStreams(ctx, v, src, pr, work); err != nil {
			return err
		}
	}
	hasAudio := pr.HasAudio && !demuxed

	ov := w.overlay(ctx, t)
	for i, p := range plans {
		if done[p.Name] {
			continue
		}
		if err := w.rendition(ctx, id, src, p, hasAudio, work, ov); err != nil {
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
	return overlayFor(ctx, w.Store, t)
}

func overlayFor(ctx context.Context, store storage.Storage, t db.Tenant) *Overlay {
	if t.BurninLogoKey == nil {
		return nil
	}
	ok, err := store.Exists(ctx, *t.BurninLogoKey)
	path, perr := store.PathFor(*t.BurninLogoKey)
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
	return putFile(ctx, w.Store, path, key)
}

func putFile(ctx context.Context, store storage.Storage, path, key string) error {
	f, err := os.Open(path) // #nosec G304 -- our own work dir
	if err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	if err := store.Put(ctx, key, f); err != nil {
		return fmt.Errorf("store %s: %w", key, err)
	}
	return nil
}

// writeMaster (re)writes the master playlist from the ready renditions and tracks.
func (w *TranscodeWorker) writeMaster(ctx context.Context, id string) error {
	if err := w.Tracks.WriteMaster(ctx, id); err != nil {
		return fmt.Errorf("write master playlist: %w", err)
	}
	return nil
}

// audioStreams creates a track for every audio stream of the source and encodes the ones
// that are not ready yet. A stream that fails to encode is marked failed; the video goes on.
func (w *TranscodeWorker) audioStreams(ctx context.Context, v db.Video, src string, pr ProbeResult, work string) error {
	streams := make([]tracks.StreamInfo, 0, len(pr.AudioStreams))
	for _, a := range pr.AudioStreams {
		code, ok := lang.Normalize(a.Language)
		if !ok {
			code = lang.Undetermined
		}
		streams = append(streams, tracks.StreamInfo{Index: a.Index, Language: code, Title: a.Title, Default: a.Default})
	}
	ts, err := w.Tracks.EnsureStreamAudio(ctx, v, streams)
	if err != nil {
		return fmt.Errorf("audio tracks: %w", err)
	}
	for _, t := range ts {
		if t.Source != "stream" || t.StreamIndex == nil || t.Status == "ready" || int(*t.StreamIndex) >= len(pr.AudioStreams) {
			continue
		}
		if err := w.Tracks.SetAudioStatus(ctx, v.ID, t.ID, "processing", "", false); err != nil {
			return err
		}
		res, err := w.encodeAudio(ctx, v.ID, src, int(*t.StreamIndex), work, false)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			logx.From(ctx).Warn("audio stream failed (continuing without it)", "stream", *t.StreamIndex, "err", err)
			if err := w.Tracks.SetAudioStatus(context.WithoutCancel(ctx), v.ID, t.ID, "failed", truncate(err.Error(), 500), false); err != nil {
				return err
			}
			continue
		}
		if err := w.Tracks.FinishAudio(ctx, v.ID, t.ID, res, false); err != nil {
			return fmt.Errorf("finish audio track: %w", err)
		}
		logx.From(ctx).Info("audio track ready", "stream", *t.StreamIndex, "language", t.Language, "dir", res.Dir)
	}
	return nil
}

// encodeAudio encodes audio stream N of src into a new audio directory and stores it.
func (w *TranscodeWorker) encodeAudio(ctx context.Context, videoID, src string, stream int, work string, upload bool) (tracks.AudioResult, error) {
	return encodeAudio(ctx, w.Tools, w.Store, videoID, src, stream, work, upload)
}

func encodeAudio(ctx context.Context, tools *Tools, store storage.Storage, videoID, src string, stream int, work string, upload bool) (tracks.AudioResult, error) {
	dir := tracks.NewDir('a')
	out := filepath.Join(work, dir)
	if err := os.MkdirAll(out, 0o750); err != nil {
		return tracks.AudioResult{}, fmt.Errorf("audio dir: %w", err)
	}
	if err := tools.EncodeAudio(ctx, src, stream, out, upload); err != nil {
		return tracks.AudioResult{}, err
	}
	st, err := InspectAudio(out)
	if err != nil {
		return tracks.AudioResult{}, fmt.Errorf("inspect audio: %w", err)
	}
	for _, f := range st.Files { // segments first, playlist last
		if err := putFile(ctx, store, filepath.Join(out, f), storage.AudioKey(videoID, dir, f)); err != nil {
			return tracks.AudioResult{}, err
		}
	}
	return tracks.AudioResult{Dir: dir, Codecs: st.Codecs, BitrateBps: st.PeakBitrate, Channels: 2,
		SizeBytes: st.TotalBytes, DurationSeconds: st.Duration}, nil
}

// subtitleStreams extracts text subtitle streams as tracks and records the streams that
// cannot be published (image-based or unsupported formats) on the video.
func (w *TranscodeWorker) subtitleStreams(ctx context.Context, v db.Video, src string, pr ProbeResult, work string) error {
	var ignored []tracks.IgnoredStream
	for _, st := range pr.SubtitleStreams {
		code, ok := lang.Normalize(st.Language)
		if !ok {
			code = lang.Undetermined
		}
		ig := tracks.IgnoredStream{Kind: "subtitle", Index: st.Index, Codec: st.Codec, Language: code}
		switch {
		case ImageSubtitleCodecs[st.Codec]:
			ig.Reason = "image-based subtitles (PGS/VobSub) can't be converted to text; upload an SRT or WebVTT file instead"
			ignored = append(ignored, ig)
			continue
		case !TextSubtitleCodecs[st.Codec]:
			ig.Reason = "unsupported subtitle format " + st.Codec
			ignored = append(ignored, ig)
			continue
		}
		out := filepath.Join(work, fmt.Sprintf("sub-%d.vtt", st.Index))
		if err := w.Tools.ExtractSubtitle(ctx, src, st.Index, out); err != nil {
			if ctx.Err() != nil {
				return err
			}
			ig.Reason = "could not be converted to WebVTT"
			ignored = append(ignored, ig)
			continue
		}
		data, err := readLimited(out, subtitle.MaxFileBytes)
		if err == nil {
			err = w.Tracks.AddStreamSubtitle(ctx, v, st.Index, code, st.Forced, data)
		}
		var ie *tracks.InputError
		switch {
		case errors.As(err, &ie):
			ig.Reason = "not usable: " + ie.Error()
			ignored = append(ignored, ig)
		case err != nil:
			return fmt.Errorf("subtitle stream %d: %w", st.Index, err)
		default:
			logx.From(ctx).Info("subtitle stream extracted", "stream", st.Index, "codec", st.Codec, "language", code)
		}
	}
	return w.Tracks.SetIgnored(ctx, v.ID, ignored)
}

func readLimited(path string, limit int) ([]byte, error) {
	f, err := os.Open(path) // #nosec G304 -- our own work dir
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b := make([]byte, limit+1)
	n, err := io.ReadFull(f, b)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if n > limit {
		return nil, &tracks.InputError{Field: "file", Msg: fmt.Sprintf("larger than %d MiB", limit>>20)}
	}
	return b[:n], nil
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
	Store  storage.Storage
	Tracks *tracks.Service
	Log    *slog.Logger
}

// Work implements river.Worker.
func (w *PurgeWorker) Work(ctx context.Context, job *river.Job[queue.PurgeArgs]) error {
	id := job.Args.VideoID
	keys := []string{storage.UploadKey(id), storage.UploadKey(id) + ".info"}
	if w.Tracks != nil { // uploaded audio files that were never encoded
		as, _, err := w.Tracks.List(ctx, id)
		if err != nil {
			return err
		}
		for _, a := range as {
			if a.Source == "upload" {
				keys = append(keys, storage.UploadKey(a.ID), storage.UploadKey(a.ID)+".info")
			}
		}
	}
	for _, k := range keys {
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
	Tracks        *tracks.Service // replaced track directories after their grace period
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
		if _, err := w.Videos.Fail(ctx, v.ID, video.ReasonUploadExpired); err != nil {
			log.Warn("expire upload", "video_id", v.ID, "err", err)
			continue
		}
		_ = w.Store.Delete(ctx, storage.UploadKey(v.ID))
		_ = w.Store.Delete(ctx, storage.UploadKey(v.ID)+".info")
		log.Info("expired abandoned upload", "video_id", v.ID)
	}
	if w.Tracks != nil {
		if n, err := w.Tracks.CollectGarbage(ctx, 500); err != nil {
			log.Warn("track garbage", "err", err)
		} else if n > 0 {
			log.Info("deleted replaced track directories", "count", n)
		}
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

// AudioTrackWorker encodes an uploaded extra audio language: probe, check the duration
// against the video (±1 s), encode once to AAC, publish in the master playlist. The video
// itself is never re-encoded.
type AudioTrackWorker struct {
	river.WorkerDefaults[queue.AudioTrackArgs]
	Pool     *pgxpool.Pool
	Videos   *video.Service
	Tracks   *tracks.Service
	Store    storage.Storage
	Tools    *Tools
	WorkDir  string
	Timeouts TimeoutPolicy
	Log      *slog.Logger
}

// MaxAudioDurationDiff is how far an uploaded audio track may differ from the video.
const MaxAudioDurationDiff = 1.0

// Timeout implements river.Worker.
func (w *AudioTrackWorker) Timeout(*river.Job[queue.AudioTrackArgs]) time.Duration {
	return w.Timeouts.Max
}

// Work implements river.Worker.
func (w *AudioTrackWorker) Work(ctx context.Context, job *river.Job[queue.AudioTrackArgs]) error {
	id := job.Args.TrackID
	log := w.Log.With("job_id", job.ID, "job_kind", job.Kind, "track_id", id, "attempt", job.Attempt)
	ctx = logx.With(ctx, log)
	t, err := db.New(w.Pool).GetAudioTrack(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		log.Info("audio track deleted; dropping job")
		return nil
	} else if err != nil {
		return err
	}
	if t.Status != "processing" {
		log.Info("audio track not waiting for an encode; dropping job", "status", t.Status)
		return nil
	}
	v, err := w.Videos.GetAny(ctx, t.VideoID)
	if err != nil || v.DeletedAt != nil {
		log.Info("video gone; dropping job")
		return nil
	}
	bg := context.WithoutCancel(ctx)
	src := storage.UploadKey(t.ID)
	fail := func(reason string) error {
		log.Warn("audio track rejected", "reason", reason)
		if err := w.Tracks.SetAudioStatus(bg, v.ID, t.ID, "failed", reason, true); err != nil {
			return err
		}
		_ = w.Store.Delete(bg, src)
		_ = w.Store.Delete(bg, src+".info")
		return nil
	}
	switch {
	case v.Status == string(video.StatusFailed):
		return fail("the video failed to process")
	case v.AudioLayout != "demuxed":
		return fail(tracks.ErrLegacyAudio.Error())
	case v.DurationSeconds == nil:
		log.Info("video not probed yet; waiting")
		return river.JobSnooze(30 * time.Second)
	}
	path, err := w.Store.PathFor(src)
	if err != nil {
		return err
	}
	if ok, err := w.Store.Exists(ctx, src); err != nil {
		return err
	} else if !ok {
		return fail("the uploaded file is missing")
	}
	pctx, pcancel := context.WithTimeout(ctx, probeTimeout)
	pr, err := w.Tools.ProbeAudio(pctx, path)
	pcancel()
	if IsInvalidInput(err) {
		return fail(err.Error())
	} else if err != nil {
		return err
	}
	if diff := math.Abs(pr.Duration - *v.DurationSeconds); diff > MaxAudioDurationDiff {
		return fail(fmt.Sprintf("the audio is %s long but the video is %s; they may differ by at most 1 second",
			fmtSeconds(pr.Duration), fmtSeconds(*v.DurationSeconds)))
	}
	work, err := os.MkdirTemp(w.WorkDir, "audio-"+t.ID+"-")
	if err != nil {
		return fmt.Errorf("work dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(work) }()
	ctx, cancel := context.WithTimeout(ctx, w.Timeouts.For(pr.Duration, 1))
	defer cancel()
	res, err := encodeAudio(ctx, w.Tools, w.Store, v.ID, path, 0, work, true)
	if err != nil {
		if job.Attempt >= job.MaxAttempts {
			return fail("encoding failed: " + truncate(err.Error(), 400))
		}
		return err
	}
	if err := w.Tracks.FinishAudio(ctx, v.ID, t.ID, res, true); err != nil {
		return fmt.Errorf("finish audio track: %w", err)
	}
	_ = w.Store.Delete(bg, src)
	_ = w.Store.Delete(bg, src+".info")
	log.Info("uploaded audio track ready", "video_id", v.ID, "language", t.Language, "dir", res.Dir, "seconds", res.DurationSeconds)
	return nil
}

func fmtSeconds(s float64) string {
	d := time.Duration(math.Round(s*10)) * time.Second / 10
	return d.String()
}
