package transcode

import (
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/video"
)

// Deps are the dependencies of the media jobs.
type Deps struct {
	Videos        *video.Service
	Store         storage.Storage
	Tools         *Tools
	WorkDir       string
	JobTimeout    time.Duration
	IncompleteTTL time.Duration
	Log           *slog.Logger
	Observer      Observer
}

// Register adds the transcode, purge and maintenance workers.
func Register(workers *river.Workers, d Deps) {
	river.AddWorker(workers, &TranscodeWorker{
		Videos: d.Videos, Store: d.Store, Tools: d.Tools, WorkDir: d.WorkDir,
		JobTimeout: d.JobTimeout, Log: d.Log, Observer: d.Observer,
	})
	river.AddWorker(workers, &PurgeWorker{Store: d.Store, Log: d.Log})
	river.AddWorker(workers, &MaintenanceWorker{Videos: d.Videos, Store: d.Store, IncompleteTTL: d.IncompleteTTL, Log: d.Log})
}

// PeriodicJobs returns the housekeeping schedule.
func PeriodicJobs() []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(10*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return queue.MaintenanceArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true}),
	}
}
