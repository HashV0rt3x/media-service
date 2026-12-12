// Package queue is the Postgres-backed job queue (River). Producers enqueue inside their own
// pgx transaction so a job exists if and only if the triggering change was committed.
package queue

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

// Queue names.
const (
	QueueTranscode = "transcode"
	QueueWebhooks  = "webhooks"
	QueueDefault   = river.QueueDefault
)

// TranscodeArgs transcodes an uploaded video into HLS.
type TranscodeArgs struct {
	VideoID string `json:"video_id"`
}

func (TranscodeArgs) Kind() string { return "transcode" }

// InsertOpts: a video has at most one live transcode job (waiting, running or retrying); up
// to 5 attempts. Finished jobs (completed/cancelled/discarded) don't block a new one, so an
// admin can re-run transcoding.
func (TranscodeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       QueueTranscode,
		MaxAttempts: 5,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: liveStates},
	}
}

var liveStates = []rivertype.JobState{
	rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
	rivertype.JobStateScheduled, rivertype.JobStateRetryable,
}

// PurgeArgs removes all stored media of a deleted video.
type PurgeArgs struct {
	VideoID string `json:"video_id"`
}

func (PurgeArgs) Kind() string { return "purge_video" }

func (PurgeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 10, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// AudioTrackArgs encodes an uploaded extra audio language of a video (never the video).
type AudioTrackArgs struct {
	TrackID string `json:"track_id"`
}

func (AudioTrackArgs) Kind() string { return "audio_track" }

// InsertOpts: ffmpeg work, so the transcode queue; one live job per track.
func (AudioTrackArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       QueueTranscode,
		MaxAttempts: 5,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: liveStates},
	}
}

// PosterArgs renders one extra poster (frame of the video, or an image fetched from a URL).
type PosterArgs struct {
	PosterID string `json:"poster_id"`
}

func (PosterArgs) Kind() string { return "poster" }

// InsertOpts: small ffmpeg/image work on the transcode queue; one live job per poster.
func (PosterArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       QueueTranscode,
		MaxAttempts: 3,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: liveStates},
	}
}

// SpritesArgs renders the hover-preview frame sheet of one version of a video (Phase 17).
type SpritesArgs struct {
	VideoID string `json:"video_id"`
	Version int32  `json:"version"`
}

func (SpritesArgs) Kind() string { return "sprites" }

// InsertOpts: ffmpeg work on the transcode queue, but behind every transcode (lowest priority:
// a preview never delays a video becoming playable); one live job per video version.
func (SpritesArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       QueueTranscode,
		Priority:    4,
		MaxAttempts: 3,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: liveStates},
	}
}

// URLImportArgs downloads the file of a compat upload from its source URL (X-Video-URL).
type URLImportArgs struct {
	UploadID string `json:"upload_id"`
}

func (URLImportArgs) Kind() string { return "url_import" }

func (URLImportArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueTranscode, MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: liveStates}}
}

// ReplaceArgs encodes the replacement file of a video as version Version (X-Replace-Video-ID).
type ReplaceArgs struct {
	VideoID string `json:"video_id"`
	Version int32  `json:"version"`
}

func (ReplaceArgs) Kind() string { return "replace" }

func (ReplaceArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueTranscode, MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: liveStates}}
}

// WebhookArgs delivers one webhook delivery row.
type WebhookArgs struct {
	DeliveryID string `json:"delivery_id"`
}

func (WebhookArgs) Kind() string { return "webhook_delivery" }

// Queue is what producers need from the job queue.
type Queue interface {
	EnqueueTranscode(ctx context.Context, tx pgx.Tx, videoID string) error
	EnqueuePurge(ctx context.Context, tx pgx.Tx, videoID string) error
	EnqueueSprites(ctx context.Context, tx pgx.Tx, videoID string, version int32) error
	EnqueueWebhook(ctx context.Context, tx pgx.Tx, deliveryID string, maxAttempts int) error
}

// River implements Queue with a River client.
type River struct {
	Client *river.Client[pgx.Tx]
}

var _ Queue = (*River)(nil)

// NewInsertOnly returns a client that can only insert jobs (used by the API).
func NewInsertOnly(pool *pgxpool.Pool, log *slog.Logger) (*River, error) {
	c, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Logger: log})
	if err != nil {
		return nil, fmt.Errorf("river client: %w", err)
	}
	return &River{Client: c}, nil
}

// WorkerConfig configures a job-working client.
type WorkerConfig struct {
	TranscodeWorkers     int
	WebhookWorkers       int
	DefaultWorkers       int
	JobTimeout           time.Duration
	RescueStuckJobsAfter time.Duration
	ErrorHandler         river.ErrorHandler
	PeriodicJobs         []*river.PeriodicJob
}

// NewWorker returns a client that works jobs with the given workers.
func NewWorker(pool *pgxpool.Pool, log *slog.Logger, workers *river.Workers, wc WorkerConfig) (*River, error) {
	if wc.DefaultWorkers < 1 {
		wc.DefaultWorkers = 2
	}
	c, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Logger: log,
		Queues: map[string]river.QueueConfig{
			QueueTranscode: {MaxWorkers: wc.TranscodeWorkers},
			QueueWebhooks:  {MaxWorkers: wc.WebhookWorkers},
			QueueDefault:   {MaxWorkers: wc.DefaultWorkers},
		},
		Workers:              workers,
		JobTimeout:           wc.JobTimeout,
		RescueStuckJobsAfter: wc.RescueStuckJobsAfter,
		ErrorHandler:         wc.ErrorHandler,
		PeriodicJobs:         wc.PeriodicJobs,
	})
	if err != nil {
		return nil, fmt.Errorf("river worker client: %w", err)
	}
	return &River{Client: c}, nil
}

// EnqueueTranscode implements Queue.
func (r *River) EnqueueTranscode(ctx context.Context, tx pgx.Tx, videoID string) error {
	if _, err := r.Client.InsertTx(ctx, tx, TranscodeArgs{VideoID: videoID}, nil); err != nil {
		return fmt.Errorf("insert transcode job: %w", err)
	}
	return nil
}

// EnqueuePurge implements Queue.
func (r *River) EnqueuePurge(ctx context.Context, tx pgx.Tx, videoID string) error {
	if _, err := r.Client.InsertTx(ctx, tx, PurgeArgs{VideoID: videoID}, nil); err != nil {
		return fmt.Errorf("insert purge job: %w", err)
	}
	return nil
}

// EnqueueWebhook implements Queue.
func (r *River) EnqueueWebhook(ctx context.Context, tx pgx.Tx, deliveryID string, maxAttempts int) error {
	_, err := r.Client.InsertTx(ctx, tx, WebhookArgs{DeliveryID: deliveryID}, &river.InsertOpts{
		Queue: QueueWebhooks, MaxAttempts: maxAttempts,
	})
	if err != nil {
		return fmt.Errorf("insert webhook job: %w", err)
	}
	return nil
}

// EnqueueAudioTrack implements tracks.Enqueuer.
func (r *River) EnqueueAudioTrack(ctx context.Context, tx pgx.Tx, trackID string) error {
	if _, err := r.Client.InsertTx(ctx, tx, AudioTrackArgs{TrackID: trackID}, nil); err != nil {
		return fmt.Errorf("insert audio track job: %w", err)
	}
	return nil
}

// EnqueuePoster schedules the rendering of a poster (inside the caller's transaction).
func (r *River) EnqueuePoster(ctx context.Context, tx pgx.Tx, posterID string) error {
	if _, err := r.Client.InsertTx(ctx, tx, PosterArgs{PosterID: posterID}, nil); err != nil {
		return fmt.Errorf("insert poster job: %w", err)
	}
	return nil
}

// EnqueueSprites schedules the frame sheet of a video version (inside the caller's transaction).
func (r *River) EnqueueSprites(ctx context.Context, tx pgx.Tx, videoID string, version int32) error {
	if _, err := r.Client.InsertTx(ctx, tx, SpritesArgs{VideoID: videoID, Version: version}, nil); err != nil {
		return fmt.Errorf("insert sprites job: %w", err)
	}
	return nil
}

// EnqueueSpritesBatch schedules the frame sheets of many videos outside a transaction (the
// backfill); jobs already waiting for the same version are not added twice.
func (r *River) EnqueueSpritesBatch(ctx context.Context, items []SpritesArgs) (int, error) {
	params := make([]river.InsertManyParams, len(items))
	for i, it := range items {
		params[i] = river.InsertManyParams{Args: it}
	}
	res, err := r.Client.InsertMany(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("insert sprites jobs: %w", err)
	}
	n := 0
	for _, x := range res {
		if !x.UniqueSkippedAsDuplicate {
			n++
		}
	}
	return n, nil
}

// EnqueueURLImport schedules the download of a compat upload's source URL.
func (r *River) EnqueueURLImport(ctx context.Context, tx pgx.Tx, uploadID string) error {
	if _, err := r.Client.InsertTx(ctx, tx, URLImportArgs{UploadID: uploadID}, nil); err != nil {
		return fmt.Errorf("insert url import job: %w", err)
	}
	return nil
}

// EnqueueReplace schedules the encode of a replacement file.
func (r *River) EnqueueReplace(ctx context.Context, tx pgx.Tx, videoID string, version int32) error {
	if _, err := r.Client.InsertTx(ctx, tx, ReplaceArgs{VideoID: videoID, Version: version}, nil); err != nil {
		return fmt.Errorf("insert replace job: %w", err)
	}
	return nil
}

// MaintenanceArgs runs periodic housekeeping (stuck/stale uploads).
type MaintenanceArgs struct{}

func (MaintenanceArgs) Kind() string { return "maintenance" }

func (MaintenanceArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueDefault, MaxAttempts: 1, UniqueOpts: river.UniqueOpts{ByPeriod: 5 * time.Minute}}
}
