// Command webhook-receiver is a minimal tenant-side receiver that verifies media-service
// webhook signatures. It is standalone (standard library only) so it can be copied.
//
//	WEBHOOK_SECRET=whsec_... go run ./examples/webhook-receiver -addr :9999
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

func verify(secret, signature, timestamp string, body []byte) bool {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)).Abs() > 5*time.Minute {
		return false // missing/old timestamp: possible replay
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(timestamp + "."))
	m.Write(body)
	want := "sha256=" + hex.EncodeToString(m.Sum(nil))
	return hmac.Equal([]byte(signature), []byte(want))
}

func main() {
	addr := flag.String("addr", ":9999", "listen address")
	flag.Parse()
	secret := os.Getenv("WEBHOOK_SECRET")
	if secret == "" {
		log.Fatal("WEBHOOK_SECRET is required")
	}
	var mu sync.Mutex
	seen := map[string]bool{} // dedupe by X-Webhook-ID: deliveries are at-least-once
	http.HandleFunc("POST /hook", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}
		if !verify(secret, r.Header.Get("X-Signature"), r.Header.Get("X-Webhook-Timestamp"), body) {
			log.Printf("REJECTED invalid signature for %q", r.Header.Get("X-Webhook-ID")) // #nosec G706 -- %q escapes control characters
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		id := r.Header.Get("X-Webhook-ID")
		mu.Lock()
		dup := seen[id]
		seen[id] = true
		mu.Unlock()
		log.Printf("VERIFIED event=%q id=%q duplicate=%v body=%q", r.Header.Get("X-Webhook-Event"), id, dup, body) // #nosec G706 -- %q escapes control characters
		w.WriteHeader(http.StatusNoContent)
	})
	srv := &http.Server{Addr: *addr, ReadHeaderTimeout: 5 * time.Second}
	log.Printf("listening on %s", *addr)
	log.Fatal(srv.ListenAndServe())
}
