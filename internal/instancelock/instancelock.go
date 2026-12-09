// Package instancelock makes sure only one process of a kind runs against a database.
//
// The API keeps resumable uploads on local storage and serialises requests for one upload
// with an in-process lock (internal/tusstore). A second API replica would have its own lock,
// so a retried PATCH landing on the other replica would race the first one again (409 or a
// corrupted file). Until uploads move to shared storage with a shared locker, the API holds a
// Postgres session advisory lock for its whole lifetime and refuses to start without it.
package instancelock

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrHeld means another process holds the lock.
var ErrHeld = errors.New("held by another process")

// Lock is a held session advisory lock on its own connection.
type Lock struct {
	pool *pgxpool.Pool
	key  int64
	conn *pgx.Conn
}

// Acquire takes the advisory lock key, waiting up to wait for a previous holder that is
// shutting down (a container being replaced) to let go. It returns ErrHeld when the lock is
// still taken after wait.
func Acquire(ctx context.Context, pool *pgxpool.Pool, key int64, wait time.Duration) (*Lock, error) {
	l := &Lock{pool: pool, key: key}
	deadline := time.Now().Add(wait)
	for {
		err := l.try(ctx)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, ErrHeld) || time.Now().After(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// try opens a dedicated connection (taken out of the pool, so the pool never recycles it) and
// asks for the lock once.
func (l *Lock) try(ctx context.Context) error {
	c, err := l.pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire connection: %w", err)
	}
	conn := c.Hijack()
	var ok bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", l.key).Scan(&ok); err != nil {
		_ = conn.Close(context.Background())
		return fmt.Errorf("advisory lock: %w", err)
	}
	if !ok {
		_ = conn.Close(context.Background())
		return ErrHeld
	}
	l.conn = conn
	return nil
}

// Watch checks the lock's connection every interval until ctx ends. A lost connection (the
// database restarted) drops the lock with it, so Watch takes it again; if another process got
// it in between, Watch calls lost and returns. While the database is unreachable it keeps
// retrying without calling lost.
func (l *Lock) Watch(ctx context.Context, interval time.Duration, log *slog.Logger, lost func(error)) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if l.conn != nil {
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := l.conn.Ping(pctx)
			cancel()
			if err == nil {
				continue
			}
			log.Warn("instance lock connection lost; taking the lock again", "err", err)
			_ = l.conn.Close(context.Background())
			l.conn = nil
		}
		switch err := l.try(ctx); {
		case err == nil:
			log.Info("instance lock taken again")
		case errors.Is(err, ErrHeld):
			lost(err)
			return
		case ctx.Err() != nil:
			return
		default:
			log.Warn("instance lock: database unreachable", "err", err)
		}
	}
}

// Release lets go of the lock.
func (l *Lock) Release() {
	if l.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = l.conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", l.key)
		_ = l.conn.Close(ctx)
		l.conn = nil
	}
}
