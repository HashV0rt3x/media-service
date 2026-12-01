// Command worker runs background jobs (transcoding, media purge, maintenance, webhooks).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/riverqueue/river"

	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/fetch"
	"media-service/internal/httpapi"
	"media-service/internal/logx"
	"media-service/internal/metrics"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/transcode"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

func main() {
	if err := run(); err != nil {
		slog.Error("worker exited", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(config.RoleWorker)
	if err != nil {
		return err
	}
	log := logx.New(os.Stdout, cfg.LogFormat, cfg.LogLevel).With("service", "worker")
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	store, err := storage.NewLocalFS(cfg.MediaRoot)
	if err != nil {
		return err
	}
	tools, err := transcode.NewTools(ctx, cfg.FFmpegThreads, cfg.FFmpegPreset)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.WorkDir, 0o750); err != nil {
		return fmt.Errorf("work dir: %w", err)
	}
	log.Info("ffmpeg ready", "encoder", tools.Encoder, "threads", cfg.FFmpegThreads, "preset", cfg.FFmpegPreset)

	// The queue client is created after the workers are registered; the service only uses
	// it at job time.
	q := &queue.River{}
	sealer, err := webhook.NewSealer(cfg.WebhookKey)
	if err != nil {
		return err
	}
	publisher := &webhook.Publisher{Queue: q, MaxAttempts: cfg.WebhookMaxAttempts}
	videos := video.NewService(pool, q, publisher, cfg.MaxUploadBytes)
	trk := tracks.New(pool, store, publisher, q)
	metrics.RegisterWorker(pool, log)
	observer := metrics.Worker{}
	workers := river.NewWorkers()
	river.AddWorker(workers, &webhook.Sender{
		Q: db.New(pool), Sealer: sealer, Client: webhook.NewHTTPClient(cfg.WebhookTimeout, cfg.WebhookAllowPrivate),
		RetryBase: cfg.WebhookRetryBase, Log: log, Observer: observer,
	})
	transcode.Register(workers, transcode.Deps{
		Pool: pool, Videos: videos, Tracks: trk, Store: store, Tools: tools, WorkDir: cfg.WorkDir,
		Timeouts: transcode.TimeoutPolicy{
			Min: cfg.TranscodeTimeoutMin, Max: cfg.TranscodeTimeoutMax, Factor: cfg.TranscodeTimeoutFactor,
		},
		IncompleteTTL: cfg.UploadCompleteTTL, Log: log, Observer: observer,
		Fetch: fetch.New(cfg.WebhookAllowPrivate), Jobs: q, MaxBytes: cfg.MaxUploadBytes,
	})
	rc, err := queue.NewWorker(pool, log, workers, queue.WorkerConfig{
		TranscodeWorkers:     cfg.TranscodeWorkers,
		WebhookWorkers:       cfg.WebhookWorkers,
		JobTimeout:           cfg.TranscodeTimeoutMax,
		RescueStuckJobsAfter: cfg.RescueStuckJobsAfter,
		PeriodicJobs:         transcode.PeriodicJobs(),
	})
	if err != nil {
		return err
	}
	q.Client = rc.Client

	ops := &http.Server{
		Addr:              cfg.MetricsAddr,
		Handler:           httpapi.NewOpsHandler(log, pool),
		ReadHeaderTimeout: 5 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("worker ops listening", "addr", cfg.MetricsAddr)
		errc <- ops.ListenAndServe()
	}()
	if err := rc.Client.Start(ctx); err != nil {
		return fmt.Errorf("start queue: %w", err)
	}
	log.Info("worker started", "transcode_workers", cfg.TranscodeWorkers, "rescue_after", cfg.RescueStuckJobsAfter.String(),
		"transcode_timeout_max", cfg.TranscodeTimeoutMax.String())

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("ops listen: %w", err)
		}
	case <-ctx.Done():
		log.Info("shutting down")
	}
	// Give running jobs a short grace period, then cancel them; River retries cancelled
	// jobs later, and finished renditions are skipped on retry.
	stopCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := rc.Client.Stop(stopCtx); err != nil {
		log.Warn("graceful stop timed out; cancelling running jobs", "err", err)
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_ = rc.Client.StopAndCancel(cctx)
	}
	shutdownCtx, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	return ops.Shutdown(shutdownCtx)
}
