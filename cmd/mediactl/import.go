package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/fetch"
	"media-service/internal/kinescopeimport"
	"media-service/internal/queue"
	"media-service/internal/storage"
	"media-service/internal/tracks"
	"media-service/internal/video"
)

// cmdImport: `mediactl import kinescope --tenant ID [--apply] …` (Phase 14). The customer's
// Kinescope token is read from KINESCOPE_API_TOKEN (never a flag: it would end up in shell
// history and process lists) and used for GET requests only. Without --apply nothing is written.
// Must run where the media storage is mounted (MEDIA_ROOT), like the api and worker.
func cmdImport(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "kinescope" {
		return errors.New("usage: mediactl import kinescope --tenant ID [--apply] [--project ID,…] [--rps 5] [--report file.json]")
	}
	fs := flag.NewFlagSet("import kinescope", flag.ContinueOnError)
	tenantID := fs.String("tenant", "", "tenant to import into")
	apply := fs.Bool("apply", false, "write (default: dry run that only reports)")
	base := fs.String("base-url", kinescopeimport.DefaultBaseURL, "Kinescope API base URL")
	rps := fs.Float64("rps", 5, "max requests per second to the Kinescope API")
	projects := fs.String("project", "", "comma-separated project ids (default: all)")
	reportPath := fs.String("report", "", "write the JSON report to this file")
	maxBytes := fs.Int64("max-bytes", 0, "max size of one source file (default: the tenant's limit)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	token := strings.TrimSpace(os.Getenv("KINESCOPE_API_TOKEN"))
	if *tenantID == "" || token == "" {
		return errors.New("--tenant and the KINESCOPE_API_TOKEN environment variable are required")
	}
	cfg, err := config.Load(config.RoleCLI)
	if err != nil {
		return err
	}
	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	store, err := storage.NewLocalFS(cfg.MediaRoot)
	if err != nil {
		return err
	}
	jobs, err := queue.NewInsertOnly(pool, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		return err
	}
	im := &kinescopeimport.Importer{
		Pool: pool, Videos: video.NewService(pool, jobs, nil, cfg.MaxUploadBytes), Tracks: tracks.New(pool, store, nil, jobs),
		Store: store, Fetch: fetch.New(false), Client: kinescopeimport.NewClient(strings.TrimRight(*base, "/"), token, *rps),
		Progress: os.Stderr,
	}
	o := kinescopeimport.Options{TenantID: *tenantID, Apply: *apply, MaxBytes: *maxBytes}
	if *projects != "" {
		o.Projects = splitList(*projects)
	}
	rep, runErr := im.Run(ctx, o)
	if *reportPath != "" {
		b, _ := json.MarshalIndent(rep, "", "  ")
		if err := os.WriteFile(*reportPath, b, 0o600); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	}
	printImportSummary(rep)
	if runErr != nil {
		return runErr
	}
	if rep.Counts["failed"] > 0 {
		return fmt.Errorf("%d items failed (see the report); run the same command again to retry them", rep.Counts["failed"])
	}
	return nil
}

func printImportSummary(rep kinescopeimport.Report) {
	w := os.Stdout
	mode := "APPLIED"
	if rep.DryRun {
		mode = "DRY RUN (nothing was written; add --apply)"
	}
	_, _ = fmt.Fprintf(w, "Kinescope import into tenant %s — %s\n", rep.TenantID, mode)
	for _, k := range []string{"would_import", "imported", "skipped", "failed", "not_downloadable"} {
		if n := rep.Counts[k]; n > 0 {
			_, _ = fmt.Fprintf(w, "  %-17s %d\n", k, n)
		}
	}
	if len(rep.Collisions) > 0 {
		_, _ = fmt.Fprintln(w, "ID COLLISIONS — nothing was imported:")
		for _, c := range rep.Collisions {
			_, _ = fmt.Fprintf(w, "  %s %s: %s\n", c.Kind, c.ID, c.Reason)
		}
	}
	if len(rep.NotDownloadable) > 0 {
		_, _ = fmt.Fprintln(w, "Videos whose source file the Kinescope API does not offer (download them in the Kinescope dashboard and upload them):")
		for _, it := range rep.NotDownloadable {
			_, _ = fmt.Fprintf(w, "  %s  %s\n", it.SourceID, it.Title)
		}
	}
	for _, it := range rep.Items {
		if it.Status == "failed" {
			_, _ = fmt.Fprintf(w, "FAILED %s %s %q: %s\n", it.Kind, it.SourceID, it.Title, it.Reason)
		}
	}
}
