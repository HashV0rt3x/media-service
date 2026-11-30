// Command worker runs background jobs (transcoding, webhooks).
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

	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/httpapi"
	"media-service/internal/logx"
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

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("ops listen: %w", err)
		}
	case <-ctx.Done():
		log.Info("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return ops.Shutdown(shutdownCtx)
}
