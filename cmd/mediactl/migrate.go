package main

import (
	"context"
	"fmt"

	"media-service/internal/config"
	"media-service/internal/db"
)

func cmdMigrate(ctx context.Context, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: mediactl migrate up|down|down-all|status")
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
	var out []string
	switch args[0] {
	case "up":
		out, err = db.MigrateUp(ctx, pool)
	case "down":
		out, err = db.MigrateDown(ctx, pool, false)
	case "down-all":
		out, err = db.MigrateDown(ctx, pool, true)
	case "status":
		out, err = db.MigrationStatus(ctx, pool)
	default:
		return fmt.Errorf("unknown migrate action %q", args[0])
	}
	if err != nil {
		return err
	}
	if len(out) == 0 {
		fmt.Println("nothing to do")
	}
	for _, l := range out {
		fmt.Println(l)
	}
	return nil
}
