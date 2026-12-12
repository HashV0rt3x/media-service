package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"

	"media-service/internal/config"
	"media-service/internal/db"
	"media-service/internal/queue"
)

// cmdSprites: "sprites backfill" queues the hover-preview frames of every ready video that has
// none for its current version. Safe to interrupt and run again: videos that got their frames no
// longer match, and a job already waiting for a video version is not queued twice.
func cmdSprites(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] != "backfill" {
		return errors.New("usage: mediactl sprites backfill [--tenant ID] [--batch 500] [--dry-run]")
	}
	fs := flag.NewFlagSet("sprites backfill", flag.ContinueOnError)
	tenant := fs.String("tenant", "", "only this tenant's videos")
	batch := fs.Int("batch", 500, "videos per round (1-5000)")
	dry := fs.Bool("dry-run", false, "only count the videos without frames")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *batch < 1 || *batch > 5000 {
		return errors.New("--batch must be 1-5000")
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
	jobs, err := queue.NewInsertOnly(pool, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		return err
	}
	p := db.VideosMissingSpritesParams{After: "00000000-0000-0000-0000-000000000000", Lim: int32(*batch)} // #nosec G115 -- 1..5000
	if *tenant != "" {
		p.TenantID = tenant
	}
	q := db.New(pool)
	found, queued := 0, 0
	for {
		rows, err := q.VideosMissingSprites(ctx, p)
		if err != nil {
			return fmt.Errorf("list videos: %w", err)
		}
		if len(rows) == 0 {
			break
		}
		found += len(rows)
		p.After = rows[len(rows)-1].ID
		if !*dry {
			items := make([]queue.SpritesArgs, len(rows))
			for i, r := range rows {
				items[i] = queue.SpritesArgs{VideoID: r.ID, Version: r.Version}
			}
			n, err := jobs.EnqueueSpritesBatch(ctx, items)
			if err != nil {
				return err
			}
			queued += n
		}
		fmt.Fprintf(os.Stderr, "… %d videos without frames so far\n", found)
	}
	if *dry {
		fmt.Printf("%d videos without frames (dry run: nothing queued)\n", found)
		return nil
	}
	fmt.Printf("%d videos without frames: %d jobs queued, %d already waiting. Run again later to see what is left.\n",
		found, queued, found-queued)
	return nil
}
