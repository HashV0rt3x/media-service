package instancelock

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"media-service/internal/db"
	"media-service/internal/dbtest"
)

func TestSecondHolderIsRefused(t *testing.T) {
	url := dbtest.NewEmpty(t)
	ctx := context.Background()
	p1, err := db.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer p1.Close()
	p2, err := db.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer p2.Close()

	const key = 42
	first, err := Acquire(ctx, p1, key, 0)
	if err != nil {
		t.Fatalf("first replica: %v", err)
	}
	start := time.Now()
	if _, err := Acquire(ctx, p2, key, 1500*time.Millisecond); !errors.Is(err, ErrHeld) {
		t.Fatalf("second replica: err = %v, want ErrHeld", err)
	}
	if time.Since(start) < time.Second {
		t.Fatal("second replica did not wait for the first one to shut down")
	}

	// The old replica stops while the new one waits: the new one starts.
	go func() { time.Sleep(500 * time.Millisecond); first.Release() }()
	second, err := Acquire(ctx, p2, key, 5*time.Second)
	if err != nil {
		t.Fatalf("replacement replica: %v", err)
	}
	defer second.Release()

	// Watch notices when someone else took the lock after a connection loss.
	_ = second.conn.Close(ctx) // the database "restarts": the session lock is gone
	third, err := Acquire(ctx, p1, key, 0)
	if err != nil {
		t.Fatalf("lock after connection loss: %v", err)
	}
	defer third.Release()
	lost := make(chan error, 1)
	wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	go second.Watch(wctx, 50*time.Millisecond, discard(), func(err error) { lost <- err })
	select {
	case err := <-lost:
		if !errors.Is(err, ErrHeld) {
			t.Fatalf("lost: %v", err)
		}
	case <-wctx.Done():
		t.Fatal("Watch did not report the lost lock")
	}
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }
