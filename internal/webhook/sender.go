package webhook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"media-service/internal/db"
	"media-service/internal/queue"
)

// Delivery statuses.
const (
	StatusPending   = "pending"
	StatusSucceeded = "succeeded"
	StatusFailed    = "failed"
)

// MaxBackoff caps the delay between attempts.
const MaxBackoff = 6 * time.Hour

// Observer receives delivery outcomes (metrics); may be nil.
type Observer interface {
	WebhookAttempt(outcome string)
}

// Sender is the River worker that performs one delivery attempt per job execution.
type Sender struct {
	river.WorkerDefaults[queue.WebhookArgs]
	Q         *db.Queries
	Sealer    *Sealer
	Client    *http.Client
	RetryBase time.Duration
	Log       *slog.Logger
	Observer  Observer
	Now       func() time.Time
}

func (s *Sender) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Backoff returns the delay before the next attempt after `attempt` failures:
// base × 2^(attempt-1), ±20 % jitter, capped at MaxBackoff.
func Backoff(base time.Duration, attempt int, jitter float64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := float64(base) * math.Pow(2, float64(attempt-1))
	if d > float64(MaxBackoff) || math.IsInf(d, 0) {
		d = float64(MaxBackoff)
	}
	d *= 1 + jitter // jitter in [-0.2, 0.2]
	return time.Duration(d)
}

// NextRetry implements river.Worker.
func (s *Sender) NextRetry(job *river.Job[queue.WebhookArgs]) time.Time {
	j := (rand.Float64()*2 - 1) * 0.2 // #nosec G404 -- jitter, not security sensitive
	return s.now().Add(Backoff(s.RetryBase, job.Attempt, j))
}

// Timeout implements river.Worker.
func (s *Sender) Timeout(*river.Job[queue.WebhookArgs]) time.Duration {
	return s.Client.Timeout + 10*time.Second
}

func (s *Sender) observe(outcome string) {
	if s.Observer != nil {
		s.Observer.WebhookAttempt(outcome)
	}
}

// Work implements river.Worker.
func (s *Sender) Work(ctx context.Context, job *river.Job[queue.WebhookArgs]) error {
	log := s.Log.With("job_id", job.ID, "job_kind", job.Kind, "delivery_id", job.Args.DeliveryID, "attempt", job.Attempt)
	d, err := s.Q.GetWebhookDelivery(ctx, job.Args.DeliveryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errors.New("delivery no longer exists"))
	}
	if err != nil {
		return err
	}
	if d.Status == StatusSucceeded {
		return nil
	}
	ep, err := s.Q.GetWebhookEndpoint(ctx, d.EndpointID)
	if errors.Is(err, pgx.ErrNoRows) {
		return river.JobCancel(errors.New("endpoint deleted"))
	}
	if err != nil {
		return err
	}
	final := job.Attempt >= job.MaxAttempts
	record := func(code *int32, msg string) error {
		status := StatusPending
		if final || !ep.Enabled {
			status = StatusFailed
		}
		var m *string
		if msg != "" {
			m = &msg
		}
		_, err := s.Q.RecordDeliveryAttempt(ctx, db.RecordDeliveryAttemptParams{ID: d.ID, Status: status, LastStatusCode: code, LastError: m})
		return err
	}
	if !ep.Enabled {
		_ = record(nil, "endpoint disabled")
		return river.JobCancel(errors.New("endpoint disabled"))
	}
	secret, err := s.Sealer.Open(ep.SecretEnc, ep.TenantID)
	if err != nil {
		_ = record(nil, "cannot decrypt endpoint secret")
		return river.JobCancel(err)
	}

	ts := s.now().Unix()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ep.Url, bytes.NewReader(d.Payload))
	if err != nil {
		_ = record(nil, "invalid endpoint url")
		return river.JobCancel(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "media-service-webhooks/1.0")
	req.Header.Set(HeaderTimestamp, strconv.FormatInt(ts, 10))
	req.Header.Set(HeaderSignature, Sign(secret, ts, d.Payload))
	req.Header.Set(HeaderEventID, d.EventID)
	req.Header.Set(HeaderEvent, d.EventType)
	req.Header.Set(HeaderDelivery, d.ID)
	if ep.Format == "compat" && (ep.BasicLogin != "" || ep.BasicPasswordEnc != nil) {
		// Kinescope-format endpoints authenticate the sender with HTTP Basic (contract §13);
		// the password is stored sealed and only decrypted here, for this request.
		pw := ""
		if ep.BasicPasswordEnc != nil {
			if pw, err = s.Sealer.OpenBasicPassword(ep.BasicPasswordEnc, ep.TenantID); err != nil {
				_ = record(nil, "cannot decrypt basic-auth password")
				return river.JobCancel(err)
			}
		}
		req.SetBasicAuth(ep.BasicLogin, pw)
	}

	start := time.Now()
	resp, err := s.Client.Do(req)
	if err != nil {
		msg := truncate(err.Error(), 500)
		if rerr := record(nil, msg); rerr != nil {
			return rerr
		}
		s.observe("error")
		log.Warn("webhook delivery failed", "url_host", req.URL.Host, "err", msg, "final", final)
		return fmt.Errorf("deliver: %s", msg)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	_ = resp.Body.Close()
	code := int32(resp.StatusCode) // #nosec G115 -- HTTP status
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if _, err := s.Q.RecordDeliveryAttempt(ctx, db.RecordDeliveryAttemptParams{ID: d.ID, Status: StatusSucceeded, LastStatusCode: &code}); err != nil {
			return err
		}
		s.observe("success")
		log.Info("webhook delivered", "event", d.EventType, "status", resp.StatusCode, "duration", time.Since(start).String())
		return nil
	}
	msg := fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
	if err := record(&code, msg); err != nil {
		return err
	}
	s.observe("http_error")
	log.Warn("webhook rejected by receiver", "status", resp.StatusCode, "final", final)
	return fmt.Errorf("receiver answered %d", resp.StatusCode)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
