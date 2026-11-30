package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

func gooseProvider(pool *pgxpool.Pool) (*goose.Provider, func() error, error) {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return nil, nil, fmt.Errorf("migrations fs: %w", err)
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, sub)
	if err != nil {
		_ = sqlDB.Close()
		return nil, nil, fmt.Errorf("goose provider: %w", err)
	}
	return p, sqlDB.Close, nil
}

// MigrateUp applies all pending application (goose) and River queue migrations.
func MigrateUp(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	p, closeDB, err := gooseProvider(pool)
	if err != nil {
		return nil, err
	}
	defer func() { _ = closeDB() }()
	res, err := p.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("goose up: %w", err)
	}
	var applied []string
	for _, r := range res {
		applied = append(applied, "app: "+r.Source.Path)
	}
	rm, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return nil, fmt.Errorf("river migrator: %w", err)
	}
	rres, err := rm.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if err != nil {
		return nil, fmt.Errorf("river migrate up: %w", err)
	}
	for _, v := range rres.Versions {
		applied = append(applied, fmt.Sprintf("river: v%d %s", v.Version, v.Name))
	}
	return applied, nil
}

// MigrateDown rolls back the most recent application migration. River's schema is
// left in place unless all is true, in which case everything (including River) is removed.
func MigrateDown(ctx context.Context, pool *pgxpool.Pool, all bool) ([]string, error) {
	p, closeDB, err := gooseProvider(pool)
	if err != nil {
		return nil, err
	}
	defer func() { _ = closeDB() }()
	var out []string
	if !all {
		r, err := p.Down(ctx)
		if err != nil {
			return nil, fmt.Errorf("goose down: %w", err)
		}
		return []string{"app: " + r.Source.Path}, nil
	}
	res, err := p.DownTo(ctx, 0)
	if err != nil {
		return nil, fmt.Errorf("goose down-to 0: %w", err)
	}
	for _, r := range res {
		out = append(out, "app: "+r.Source.Path)
	}
	rm, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return nil, fmt.Errorf("river migrator: %w", err)
	}
	rres, err := rm.Migrate(ctx, rivermigrate.DirectionDown, &rivermigrate.MigrateOpts{TargetVersion: -1})
	if err != nil {
		return nil, fmt.Errorf("river migrate down: %w", err)
	}
	for _, v := range rres.Versions {
		out = append(out, fmt.Sprintf("river: v%d %s", v.Version, v.Name))
	}
	return out, nil
}

// MigrationStatus lists application migrations and whether they are applied.
func MigrationStatus(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	p, closeDB, err := gooseProvider(pool)
	if err != nil {
		return nil, err
	}
	defer func() { _ = closeDB() }()
	st, err := p.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("goose status: %w", err)
	}
	out := make([]string, 0, len(st))
	for _, s := range st {
		out = append(out, fmt.Sprintf("%-8s %s", s.State, s.Source.Path))
	}
	return out, nil
}

// InTx runs fn inside a transaction, committing on success and rolling back on error.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}
