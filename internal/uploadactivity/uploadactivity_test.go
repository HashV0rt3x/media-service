package uploadactivity

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestProgress(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
	r := New(c.now)
	if !r.LastProgress("a").IsZero() {
		t.Fatal("progress before any upload")
	}
	b := r.Track("a", io.NopCloser(strings.NewReader("hello world")), nil)
	buf := make([]byte, 4)
	if _, err := b.Read(buf); err != nil {
		t.Fatal(err)
	}
	if got := r.LastProgress("a"); !got.Equal(c.now()) {
		t.Fatalf("LastProgress = %v, want %v", got, c.now())
	}
	// Within markEvery: not re-recorded (throttled); after it: recorded.
	c.add(500 * time.Millisecond)
	_, _ = b.Read(buf)
	if got := r.LastProgress("a"); got.Equal(c.now()) {
		t.Fatal("progress recorded more often than markEvery")
	}
	c.add(time.Second)
	_, _ = b.Read(buf)
	if got := r.LastProgress("a"); !got.Equal(c.now()) {
		t.Fatalf("LastProgress = %v, want %v", got, c.now())
	}
	// Another user is not affected; a body with no bytes records nothing.
	if !r.LastProgress("b").IsZero() {
		t.Fatal("progress leaked to another admin")
	}
	e := r.Track("b", io.NopCloser(strings.NewReader("")), nil)
	if _, err := e.Read(buf); !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v", err)
	}
	if !r.LastProgress("b").IsZero() {
		t.Fatal("empty read recorded progress")
	}
	b.Done()
	e.Done()
}

// blockingReader blocks in Read until unblocked, like a request body waiting for the network.
type blockingReader struct{ unblock chan struct{} }

func (b *blockingReader) Read(p []byte) (int, error) {
	<-b.unblock
	return 0, errors.New("i/o timeout")
}
func (b *blockingReader) Close() error { return nil }

func TestRevoke(t *testing.T) {
	r := New(nil)
	br := &blockingReader{unblock: make(chan struct{})}
	var once sync.Once
	blocked := r.Track("a", br, func() { once.Do(func() { close(br.unblock) }) })
	other := r.Track("b", io.NopCloser(strings.NewReader("data")), nil)
	flowing := r.Track("a", io.NopCloser(strings.NewReader("more data")), nil)

	errc := make(chan error, 1)
	go func() {
		_, err := blocked.Read(make([]byte, 8))
		errc <- err
	}()
	time.Sleep(20 * time.Millisecond)
	if n := r.Revoke("a"); n != 2 {
		t.Fatalf("Revoke stopped %d bodies, want 2", n)
	}
	select {
	case err := <-errc:
		if !errors.Is(err, ErrRevoked) {
			t.Fatalf("blocked read err = %v, want ErrRevoked", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked read was not unblocked by Revoke")
	}
	if _, err := flowing.Read(make([]byte, 4)); !errors.Is(err, ErrRevoked) {
		t.Fatalf("read after revoke err = %v, want ErrRevoked", err)
	}
	if !r.LastProgress("a").IsZero() {
		t.Fatal("progress kept after revoke")
	}
	if _, err := other.Read(make([]byte, 4)); err != nil {
		t.Fatalf("other admin's body affected: %v", err)
	}
	// Uploads started after the revocation are tracked normally (their tokens are checked
	// separately against upload_tokens_valid_after).
	next := r.Track("a", io.NopCloser(strings.NewReader("x")), nil)
	if _, err := next.Read(make([]byte, 1)); err != nil {
		t.Fatalf("new body after revoke: %v", err)
	}
	for _, b := range []*Body{blocked, other, flowing, next} {
		b.Done()
	}
}

func TestNilRegistry(t *testing.T) {
	var r *Registry
	b := r.Track("a", io.NopCloser(strings.NewReader("abc")), nil)
	if _, err := b.Read(make([]byte, 3)); err != nil {
		t.Fatal(err)
	}
	b.Done()
	if r.Revoke("a") != 0 || !r.LastProgress("a").IsZero() {
		t.Fatal("nil registry should do nothing")
	}
}
