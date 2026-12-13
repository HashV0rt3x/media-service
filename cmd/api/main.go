// Command api runs the media-service HTTP API.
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

	"media-service/internal/admin"
	"media-service/internal/auth"
	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/fetch"
	"media-service/internal/httpapi"
	"media-service/internal/instancelock"
	"media-service/internal/kinescopecompat"
	"media-service/internal/logx"
	"media-service/internal/metrics"
	"media-service/internal/queue"
	"media-service/internal/ratelimit"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/uploadactivity"
	"media-service/internal/video"
	"media-service/internal/webhook"
)

// apiUploadsLockKey is the Postgres advisory lock the single api process holds ("mediaapi").
const apiUploadsLockKey int64 = 0x6d65646961617069

func main() {
	if err := run(); err != nil {
		slog.Error("api exited", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(config.RoleAPI)
	if err != nil {
		return err
	}
	log := logx.New(os.Stdout, cfg.LogFormat, cfg.LogLevel).With("service", "api")
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	metrics.RegisterQoE()
	store, err := storage.NewLocalFS(cfg.MediaRoot)
	if err != nil {
		return err
	}
	// Resumable uploads live on local storage and are locked in-process (internal/tusstore):
	// a second replica would race the first on the same upload (HTTP 409, corrupted files).
	lock, err := instancelock.Acquire(ctx, pool, apiUploadsLockKey, 30*time.Second)
	if errors.Is(err, instancelock.ErrHeld) {
		return errors.New("another api process is running against this database: uploads are on local storage " +
			"and locked in-process, so run exactly one api replica (Swarm: replicas: 1, update order stop-first)")
	}
	if err != nil {
		return fmt.Errorf("instance lock: %w", err)
	}
	defer lock.Release()
	go lock.Watch(ctx, 15*time.Second, log, func(err error) {
		log.Error("another api process took the instance lock; shutting down", "err", err)
		stop()
	})
	jobs, err := queue.NewInsertOnly(pool, log)
	if err != nil {
		return err
	}
	sealer, err := webhook.NewSealer(cfg.WebhookKey)
	if err != nil {
		return err
	}
	publisher := &webhook.Publisher{Queue: jobs, MaxAttempts: cfg.WebhookMaxAttempts}
	videos := video.NewService(pool, jobs, publisher, cfg.MaxUploadBytes)
	trk := tracks.New(pool, store, publisher, jobs)
	var adminHandler http.Handler
	var adminGrants httpapi.AdminUploadGrants
	// Upload bodies of admin-issued tokens (session keepalive, revocation). In-process is enough:
	// one api process handles all tus requests (instancelock above).
	activity := uploadactivity.New(nil)
	// Short-lived HLS links of the player pages and their refresh limits (Phase 18), one for
	// every host so the limits count all refresh endpoints together.
	pageLinks := httpapi.NewPageLinks(cfg, auth.NewSecureLinker(cfg.SecureLinkSecret))
	if cfg.AdminEnabled {
		admin.ClientIP = httpapi.ClientIPFrom
		as, err := admin.New(admin.Deps{
			Config: admin.Config{
				SessionIdle: cfg.AdminSessionIdle, SessionMax: cfg.AdminSessionMax, Require2FA: cfg.AdminRequire2FA,
				LockoutFailures: cfg.AdminLockoutFailures, LockoutDuration: cfg.AdminLockoutDuration,
				GrafanaURL: cfg.GrafanaURL, TokenSecret: cfg.TokenSecret, PublicURL: cfg.PublicBaseURL.String(),
				UploadChunkMB: cfg.UploadChunkMB, Issuer: cfg.TOTPIssuer,
				BrandName: cfg.BrandName, BrandLogoFile: cfg.BrandLogoFile, BrandIconFile: cfg.BrandIconFile,
			},
			Pool: pool, Videos: videos, Store: store, Sealer: sealer,
			Signer: auth.NewSigner(cfg.TokenSecret), Links: auth.NewSecureLinker(cfg.SecureLinkSecret),
			Queue: jobs, Tracks: trk, WebhookMaxAttempts: cfg.WebhookMaxAttempts, Log: log,
			Uploads: activity, PageLinks: pageLinks,
		})
		if err != nil {
			return err
		}
		adminHandler = as.Handler()
		adminGrants = as
	}
	compatHosts := map[string]http.Handler{}
	if cfg.CompatAPIHost != "" || cfg.CompatPlayerHost != "" {
		cd := kinescopecompat.Deps{
			Pool: pool, Videos: videos, Tracks: trk, Store: store, Links: auth.NewSecureLinker(cfg.SecureLinkSecret),
			Sealer: sealer, Jobs: jobs, Tokens: auth.NewCompatTokenAuthenticator(db.New(pool)),
			Signer: auth.NewSigner(cfg.TokenSecret),
			Fetch:  fetch.New(cfg.WebhookAllowPrivate), Uploads: store,
			PlayerBaseURL: cfg.CompatURL(cfg.CompatPlayerHost), MediaBaseURL: cfg.PublicBaseURL.String(),
			UploaderBaseURL: cfg.CompatURL(cfg.CompatUploaderHost), MaxUploadBytes: cfg.MaxUploadBytes,
			LinkTTL: cfg.PlaybackTTL, WebhookAllowPrivate: cfg.WebhookAllowPrivate,
			TokenLimit:    ratelimit.New(cfg.RateLimitRPS, cfg.RateLimitBurst),
			AuthFailLimit: ratelimit.New(cfg.AuthFailRateRPS, cfg.AuthFailRateBurst),
			PublicLimit:   ratelimit.New(cfg.PublicRateRPS, cfg.PublicRateBurst),
			ClientIP:      httpapi.ClientIPFrom,
			PageLinks:     pageLinks,
		}
		if cfg.CompatAPIHost != "" {
			compatHosts[cfg.CompatAPIHost] = kinescopecompat.NewAPI(cd)
		}
		if cfg.CompatPlayerHost != "" {
			ph := kinescopecompat.NewPlayer(cd)
			compatHosts[cfg.CompatPlayerHost] = ph
			compatHosts[cfg.CompatPlayerScriptHost] = ph // the same host unless configured
		}
		if cfg.CompatUploaderHost != "" {
			up, err := kinescopecompat.NewUploader(cd)
			if err != nil {
				return err
			}
			compatHosts[cfg.CompatUploaderHost] = up
		}
		log.Info("kinescope-compatible API enabled", "api_host", cfg.CompatAPIHost, "uploader_host", cfg.CompatUploaderHost,
			"player_host", cfg.CompatPlayerHost)
	}
	handler, err := httpapi.NewRouter(httpapi.Deps{
		Config:   cfg,
		Log:      log,
		DB:       pool,
		Videos:   videos,
		APIKeys:  auth.NewAPIKeyAuthenticator(db.New(pool)),
		Signer:   auth.NewSigner(cfg.TokenSecret),
		Links:    auth.NewSecureLinker(cfg.SecureLinkSecret),
		Uploads:  store,
		Pool:     pool,
		Sealer:   sealer,
		Webhooks: publisher,
		Tracks:   trk,
		Admin:    adminHandler,

		AdminGrants:    adminGrants,
		UploadActivity: activity,
		PageLinks:      pageLinks,

		CompatHosts: compatHosts,
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No ReadTimeout/WriteTimeout: resumable upload PATCH requests can be long-lived.
	}
	errc := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", cfg.HTTPAddr)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("listen: %w", err)
		}
	case <-ctx.Done():
		log.Info("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	return nil
}
