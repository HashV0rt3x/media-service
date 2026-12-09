// Package tusstore builds the tusd store composer shared by every tus endpoint of the API.
//
// The composer always carries a locker. Without one, tusd lets two requests touch the same
// upload at once: a PATCH the client gave up on (connection cut mid-chunk, bytes still
// draining through the proxies) keeps appending while the client's retry asks HEAD for the
// offset and PATCHes from there. The retry then either gets 409 (the server offset moved on
// under it) or both requests append and the file is corrupted. With the locker, the HEAD of
// the retry asks the stale PATCH to stop; that PATCH saves what it received and releases the
// upload, so HEAD reports the real offset and the next PATCH continues from it.
//
// ResumeStalePatch covers the other half: browsers transparently re-send a request that
// failed on a reused keep-alive connection, so the PATCH that was cut arrives again with its
// old Upload-Offset after the server already stored part of it. Plain tus answers 409; the
// middleware drops the part of the body the server already has and lets the rest continue.
package tusstore

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/tus/tusd/v2/pkg/filestore"
	tusd "github.com/tus/tusd/v2/pkg/handler"
	"github.com/tus/tusd/v2/pkg/memorylocker"
)

// stalePatches counts PATCH requests continued from the stored offset instead of failing with
// 409: each one is a chunk that broke off and was re-sent (a flaky client link).
var stalePatches = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "media_tus_stale_patch_resumed_total",
	Help: "tus PATCH requests behind the stored offset that were continued from it instead of failing with 409.",
})

func init() { prometheus.MustRegister(stalePatches) }

var (
	mu      sync.Mutex
	lockers = map[string]*memorylocker.MemoryLocker{}
)

// Composer returns a store composer writing uploads into dir. Every composer of one process
// for the same dir shares one locker, so two tus handlers on one directory (the API and the
// compatibility uploader) still serialise access to an upload.
//
// The locker is in-process: all requests for an upload must reach the same API process. The
// API refuses to start a second replica on local upload storage (see cmd/api).
func Composer(dir string) *tusd.StoreComposer {
	c := tusd.NewStoreComposer()
	filestore.New(dir).UseIn(c)
	lockerFor(dir).UseIn(c)
	return c
}

func lockerFor(dir string) *memorylocker.MemoryLocker {
	mu.Lock()
	defer mu.Unlock()
	l, ok := lockers[dir]
	if !ok {
		l = memorylocker.New()
		lockers[dir] = l
	}
	return l
}

// ResumeStalePatch wraps a tusd handler (mounted so that r.URL.Path is "/<upload id>") using
// Composer(dir). A PATCH whose Upload-Offset is behind the stored offset (the re-sent copy of
// a request that was cut after part of it was stored) is continued instead of answered 409:
// the bytes the server already has are read and dropped, Upload-Offset becomes the stored
// offset and tusd appends the rest. A tus upload is immutable at a given offset, so the
// dropped bytes are the ones already stored; each byte is still written exactly once. A PATCH
// ahead of the stored offset is passed through unchanged (tusd answers 409 and the client
// asks HEAD).
func ResumeStalePatch(dir string, log *slog.Logger, next http.Handler) http.Handler {
	store := filestore.New(dir)
	locker := lockerFor(dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.ContentLength <= 0 {
			next.ServeHTTP(w, r)
			return
		}
		id := strings.Trim(r.URL.Path, "/")
		claimed, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
		if err != nil || claimed < 0 || id == "" || strings.Contains(id, "/") || !filepath.IsLocal(id) {
			next.ServeHTTP(w, r)
			return
		}
		stored, ok := storedOffset(r.Context(), store, locker, id)
		if !ok || claimed >= stored {
			next.ServeHTTP(w, r)
			return
		}
		skip := min(stored-claimed, r.ContentLength)
		if _, err := io.CopyN(io.Discard, r.Body, skip); err != nil {
			return // the client went away while re-sending bytes the server has
		}
		r.ContentLength -= skip
		r.Header.Set("Content-Length", strconv.FormatInt(r.ContentLength, 10))
		r.Header.Set("Upload-Offset", strconv.FormatInt(stored, 10))
		stalePatches.Inc()
		log.Info("tus PATCH behind the stored offset: continuing from it", "upload_id", id,
			"client_offset", claimed, "stored_offset", stored, "dropped_bytes", skip)
		next.ServeHTTP(w, r)
	})
}

// storedOffset reads an upload's offset under its lock, so a PATCH still writing to it (the
// stale copy) is asked to stop and save first.
func storedOffset(ctx context.Context, store filestore.FileStore, locker *memorylocker.MemoryLocker, id string) (int64, bool) {
	lock, err := locker.NewLock(id)
	if err != nil {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := lock.Lock(ctx, func() {}); err != nil {
		return 0, false
	}
	defer func() { _ = lock.Unlock() }()
	up, err := store.GetUpload(ctx, id)
	if err != nil {
		return 0, false
	}
	info, err := up.GetInfo(ctx)
	if err != nil {
		return 0, false
	}
	return info.Offset, true
}
