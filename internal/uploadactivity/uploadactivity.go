// Package uploadactivity tracks the request bodies of resumable uploads made with upload tokens
// issued to admin-panel users (Phase 16). It answers two questions for the admin panel:
//
//   - Did this user's upload bytes actually move recently? The session keepalive extends the
//     idle timeout only then, so a paused or stalled upload never keeps a session alive.
//   - Revoke: stop every in-flight upload body of a user right now (logout, account disabled,
//     role downgraded). The next Read of each body fails and a body blocked in a read is
//     unblocked through its abort function (http.ResponseController.SetReadDeadline).
//
// The registry is in-process. That is sufficient because the api runs as a single process on
// local upload storage (ADR 0015, internal/instancelock); every tus request reaches this
// process. A nil *Registry is valid and does nothing.
package uploadactivity

import (
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// ErrRevoked is returned by Read on a body whose user's uploads were revoked.
var ErrRevoked = errors.New("upload revoked")

// markEvery bounds how often a body records progress (Read is called for every few KB).
const markEvery = time.Second

// Registry is safe for concurrent use.
type Registry struct {
	now func() time.Time

	mu     sync.Mutex
	admins map[string]*admin
}

type admin struct {
	last    time.Time
	streams map[*Body]struct{}
}

// New returns an empty registry. now may be nil (time.Now).
func New(now func() time.Time) *Registry {
	if now == nil {
		now = time.Now
	}
	return &Registry{now: now, admins: map[string]*admin{}}
}

// Body wraps one request body.
type Body struct {
	rc       io.ReadCloser
	reg      *Registry
	adminID  string
	abort    func()
	revoked  atomic.Bool
	lastMark atomic.Int64 // unix nanos of the last recorded progress
}

// Track wraps body for adminID. abort (may be nil) must unblock a Read in progress; it is
// called once when the user's uploads are revoked. Call Done when the request is over.
func (r *Registry) Track(adminID string, body io.ReadCloser, abort func()) *Body {
	b := &Body{rc: body, reg: r, adminID: adminID, abort: abort}
	if r == nil || adminID == "" {
		return b
	}
	r.mu.Lock()
	a := r.get(adminID)
	a.streams[b] = struct{}{}
	r.mu.Unlock()
	return b
}

func (r *Registry) get(adminID string) *admin {
	a, ok := r.admins[adminID]
	if !ok {
		a = &admin{streams: map[*Body]struct{}{}}
		r.admins[adminID] = a
	}
	return a
}

// Read reads from the wrapped body and records progress.
func (b *Body) Read(p []byte) (int, error) {
	if b.revoked.Load() {
		return 0, ErrRevoked
	}
	n, err := b.rc.Read(p)
	if b.revoked.Load() {
		return n, ErrRevoked
	}
	if n > 0 && b.reg != nil && b.adminID != "" {
		now := b.reg.now()
		if now.UnixNano()-b.lastMark.Load() >= int64(markEvery) {
			b.lastMark.Store(now.UnixNano())
			b.reg.mark(b.adminID, now)
		}
	}
	return n, err
}

// Close closes the wrapped body.
func (b *Body) Close() error { return b.rc.Close() }

// Done unregisters the body (the request is over).
func (b *Body) Done() {
	r := b.reg
	if r == nil || b.adminID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.admins[b.adminID]; ok {
		delete(a.streams, b)
		r.prune(b.adminID, a)
	}
}

// prune drops an admin entry that has no streams and no recent progress (caller holds mu).
func (r *Registry) prune(adminID string, a *admin) {
	if len(a.streams) == 0 && r.now().Sub(a.last) > time.Hour {
		delete(r.admins, adminID)
	}
}

func (r *Registry) mark(adminID string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.get(adminID)
	if at.After(a.last) {
		a.last = at
	}
}

// LastProgress returns when bytes of adminID's uploads last arrived (zero if never/unknown).
func (r *Registry) LastProgress(adminID string) time.Time {
	if r == nil {
		return time.Time{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if a, ok := r.admins[adminID]; ok {
		return a.last
	}
	return time.Time{}
}

// Revoke stops every in-flight upload body of adminID and forgets its progress. It returns the
// number of bodies stopped.
func (r *Registry) Revoke(adminID string) int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	a, ok := r.admins[adminID]
	var streams []*Body
	if ok {
		for b := range a.streams {
			streams = append(streams, b)
		}
		delete(r.admins, adminID)
	}
	r.mu.Unlock()
	for _, b := range streams {
		b.revoked.Store(true)
		if b.abort != nil {
			b.abort()
		}
	}
	return len(streams)
}
