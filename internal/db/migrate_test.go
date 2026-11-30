package db_test

import (
	"context"
	"strings"
	"testing"

	"media-service/internal/db"
	"media-service/internal/dbtest"
)

func TestMigrationsUpDownUp(t *testing.T) {
	ctx := context.Background()
	pool, err := db.Connect(ctx, dbtest.NewEmpty(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	tableCount := func() int {
		var n int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables
			WHERE table_schema='public' AND table_name IN
			('tenants','api_keys','videos','renditions','webhook_endpoints','webhook_deliveries','river_job')`).Scan(&n)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	steps := []struct {
		name      string
		run       func() ([]string, error)
		wantTable int
	}{
		{"up", func() ([]string, error) { return db.MigrateUp(ctx, pool) }, 7},
		{"up again is a no-op", func() ([]string, error) { return db.MigrateUp(ctx, pool) }, 7},
		{"down all", func() ([]string, error) { return db.MigrateDown(ctx, pool, true) }, 0},
		{"up after down", func() ([]string, error) { return db.MigrateUp(ctx, pool) }, 7},
		{"down one step", func() ([]string, error) { return db.MigrateDown(ctx, pool, false) }, 7}, // only the latest migration rolled back
	}
	for _, s := range steps {
		out, err := s.run()
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if got := tableCount(); got != s.wantTable {
			t.Fatalf("%s: %d tables, want %d (applied: %s)", s.name, got, s.wantTable, strings.Join(out, ", "))
		}
	}
	st, err := db.MigrationStatus(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(st) < 2 || !strings.HasPrefix(st[0], "applied") || !strings.HasPrefix(st[len(st)-1], "pending") {
		t.Fatalf("status after down: %v", st)
	}
}
