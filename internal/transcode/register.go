package transcode

import (
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"media-service/internal/fetch"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/video"
)

// Deps are the dependencies of the media jobs.
type Deps struct {
	Pool          *pgxpool.Pool
	Videos        *video.Service
	Tracks        *tracks.Service
	Store         storage.Storage
	Tools         *Tools
	WorkDir       string
	Timeouts      TimeoutPolicy
	IncompleteTTL time.Duration
	Log           *slog.Logger
	Observer      Observer
	// Compatibility uploader (Phase 14): downloads from URLs and replacement encodes.
	Fetch    *fetch.Fetcher
	Jobs     ReplaceEnqueuer
	MaxBytes int64
}

// Register adds the transcode, audio track, poster, sprites, purge and maintenance workers.
func Register(workers *river.Workers, d Deps) {
	river.AddWorker(workers, &TranscodeWorker{
		Pool: d.Pool, Videos: d.Videos, Tracks: d.Tracks, Store: d.Store, Tools: d.Tools, WorkDir: d.WorkDir,
		Timeouts: d.Timeouts, Log: d.Log, Observer: d.Observer,
	})
	river.AddWorker(workers, &AudioTrackWorker{
		Pool: d.Pool, Videos: d.Videos, Tracks: d.Tracks, Store: d.Store, Tools: d.Tools, WorkDir: d.WorkDir,
		Timeouts: d.Timeouts, Log: d.Log,
	})
	river.AddWorker(workers, &ImportWorker{Pool: d.Pool, Videos: d.Videos, Tracks: d.Tracks, Store: d.Store, Fetch: d.Fetch,
		Jobs: d.Jobs, MaxBytes: d.MaxBytes, Log: d.Log})
	river.AddWorker(workers, &ReplaceWorker{Pool: d.Pool, Tracks: d.Tracks, Store: d.Store, Tools: d.Tools, WorkDir: d.WorkDir,
		Timeouts: d.Timeouts, Log: d.Log})
	river.AddWorker(workers, &PosterWorker{Pool: d.Pool, Store: d.Store, Tools: d.Tools, Images: d.Fetch, WorkDir: d.WorkDir, Log: d.Log})
	river.AddWorker(workers, &SpritesWorker{Pool: d.Pool, Store: d.Store, Tools: d.Tools, WorkDir: d.WorkDir, Log: d.Log})
	river.AddWorker(workers, &PurgeWorker{Store: d.Store, Tracks: d.Tracks, Log: d.Log})
	river.AddWorker(workers, &MaintenanceWorker{Videos: d.Videos, Tracks: d.Tracks, Store: d.Store, IncompleteTTL: d.IncompleteTTL, Log: d.Log})
}

// PeriodicJobs returns the housekeeping schedule.
func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(10*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return queue.MaintenanceArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true}),
	}
}
