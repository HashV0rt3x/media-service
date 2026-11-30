// Package metrics defines the service's Prometheus metrics beyond HTTP: worker job outcomes,
// queue depth, library/storage gauges and player QoE.
package metrics

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
)

var (
	transcodeRendition = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "media_transcode_rendition_duration_seconds",
		Help:    "Wall time to produce one HLS rendition.",
		Buckets: []float64{1, 2, 5, 10, 30, 60, 120, 300, 600, 1200, 1800, 3600, 7200},
	}, []string{"rendition"})
	transcodeJobs = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_transcode_jobs_total",
		Help: "Transcode job executions by outcome (success, retry, failed, invalid_input, deleted, duplicate, invalid_state).",
	}, []string{"outcome"})
	transcodeJobDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "media_transcode_job_duration_seconds",
		Help:    "Wall time of a transcode job execution.",
		Buckets: []float64{1, 5, 10, 30, 60, 120, 300, 600, 1800, 3600, 7200, 14400},
	}, []string{"outcome"})
	webhookAttempts = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "media_webhook_attempts_total",
		Help: "Webhook delivery attempts by outcome (success, http_error, error).",
	}, []string{"outcome"})
)

// Worker implements transcode.Observer and webhook.Observer.
type Worker struct{}

// RenditionDone records one finished rendition.
func (Worker) RenditionDone(name string, d time.Duration) {
	transcodeRendition.WithLabelValues(name).Observe(d.Seconds())
}

// JobDone records a transcode job execution.
func (Worker) JobDone(outcome string, d time.Duration) {
	transcodeJobs.WithLabelValues(outcome).Inc()
	transcodeJobDuration.WithLabelValues(outcome).Observe(d.Seconds())
}

// WebhookAttempt records a delivery attempt.
func (Worker) WebhookAttempt(outcome string) { webhookAttempts.WithLabelValues(outcome).Inc() }

// Known label values are initialised at 0 so the first event after a restart is visible to
// rate()/increase() (a series that is born at 1 has no observable increase).
var (
	renditionNames  = []string{"360p", "720p", "1080p"}
	jobOutcomes     = []string{"success", "retry", "failed", "invalid_input", "deleted", "duplicate", "invalid_state"}
	webhookOutcomes = []string{"success", "http_error", "error"}
)

// RegisterWorker registers worker metrics and the database collector.
func RegisterWorker(pool *pgxpool.Pool, log *slog.Logger) {
	prometheus.MustRegister(transcodeRendition, transcodeJobs, transcodeJobDuration, webhookAttempts)
	prometheus.MustRegister(&dbCollector{pool: pool, log: log})
	for _, r := range renditionNames {
		transcodeRendition.WithLabelValues(r)
	}
	for _, o := range jobOutcomes {
		transcodeJobs.WithLabelValues(o)
		transcodeJobDuration.WithLabelValues(o)
	}
	for _, o := range webhookOutcomes {
		webhookAttempts.WithLabelValues(o)
	}
}

// knownJobs are the (queue, kind) pairs of this service's River jobs.
var knownJobs = [][2]string{
	{"transcode", "transcode"}, {"webhooks", "webhook_delivery"}, {"default", "purge_video"}, {"default", "maintenance"},
}

// dbCollector reads queue depth and library gauges from Postgres at scrape time.
type dbCollector struct {
	pool *pgxpool.Pool
	log  *slog.Logger
}

var (
	queueJobsDesc   = prometheus.NewDesc("media_queue_jobs", "Jobs in the queue by queue, kind and state.", []string{"queue", "kind", "state"}, nil)
	queueOldestDesc = prometheus.NewDesc("media_queue_oldest_available_seconds", "Age of the oldest available (waiting) job per queue.", []string{"queue"}, nil)
	videosDesc      = prometheus.NewDesc("media_videos", "Live videos by status.", []string{"tenant", "status"}, nil)
	storageDesc     = prometheus.NewDesc("media_storage_bytes", "Stored bytes of live videos by kind (source, hls).", []string{"tenant", "kind"}, nil)
	videoSecsDesc   = prometheus.NewDesc("media_ready_video_seconds", "Total duration of ready videos.", []string{"tenant"}, nil)
	readySrcDesc    = prometheus.NewDesc("media_ready_source_bytes", "Source bytes of ready videos (for cost per video hour).", []string{"tenant"}, nil)
	scrapeErrDesc   = prometheus.NewDesc("media_db_collector_errors", "1 if the last database collection failed.", nil, nil)
)

func (c *dbCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range []*prometheus.Desc{queueJobsDesc, queueOldestDesc, videosDesc, storageDesc, videoSecsDesc, readySrcDesc, scrapeErrDesc} {
		ch <- d
	}
}

func (c *dbCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	failed := 0.0
	if err := c.collect(ctx, ch); err != nil {
		failed = 1
		c.log.Warn("metrics db collection failed", "err", err)
	}
	ch <- prometheus.MustNewConstMetric(scrapeErrDesc, prometheus.GaugeValue, failed)
}

func (c *dbCollector) collect(ctx context.Context, ch chan<- prometheus.Metric) error {
	rows, err := c.pool.Query(ctx, `SELECT queue, kind, state::text, count(*) FROM river_job
		WHERE state IN ('available','scheduled','running','retryable') GROUP BY 1,2,3`)
	if err != nil {
		return err
	}
	// Known queue/kind pairs are always reported (0 when idle) so dashboards show "0", not "No data".
	counts := map[[3]string]int64{}
	for _, qk := range knownJobs {
		for _, st := range []string{"available", "scheduled", "running", "retryable"} {
			counts[[3]string{qk[0], qk[1], st}] = 0
		}
	}
	for rows.Next() {
		var q, k, s string
		var n int64
		if err := rows.Scan(&q, &k, &s, &n); err != nil {
			rows.Close()
			return err
		}
		counts[[3]string{q, k, s}] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for key, n := range counts {
		ch <- prometheus.MustNewConstMetric(queueJobsDesc, prometheus.GaugeValue, float64(n), key[0], key[1], key[2])
	}

	rows, err = c.pool.Query(ctx, `SELECT queue, EXTRACT(EPOCH FROM now() - min(scheduled_at))::float8 FROM river_job
		WHERE state = 'available' GROUP BY 1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var q string
		var age float64
		if err := rows.Scan(&q, &age); err != nil {
			rows.Close()
			return err
		}
		ch <- prometheus.MustNewConstMetric(queueOldestDesc, prometheus.GaugeValue, max(age, 0), q)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	rows, err = c.pool.Query(ctx, `SELECT tenant_id::text, status, count(*),
			COALESCE(sum(source_size_bytes), 0)::float8,
			COALESCE(sum(duration_seconds) FILTER (WHERE status = 'ready'), 0)::float8,
			COALESCE(sum(source_size_bytes) FILTER (WHERE status = 'ready'), 0)::float8
		FROM videos WHERE deleted_at IS NULL GROUP BY 1, 2`)
	if err != nil {
		return err
	}
	source := map[string]float64{}
	secs := map[string]float64{}
	readySrc := map[string]float64{}
	for rows.Next() {
		var t, s string
		var n int64
		var src, dur, rsrc float64
		if err := rows.Scan(&t, &s, &n, &src, &dur, &rsrc); err != nil {
			rows.Close()
			return err
		}
		ch <- prometheus.MustNewConstMetric(videosDesc, prometheus.GaugeValue, float64(n), t, s)
		source[t] += src
		secs[t] += dur
		readySrc[t] += rsrc
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	hls := map[string]float64{}
	rows, err = c.pool.Query(ctx, `SELECT v.tenant_id::text, COALESCE(sum(r.size_bytes), 0)::float8
		FROM renditions r JOIN videos v ON v.id = r.video_id
		WHERE v.deleted_at IS NULL AND r.status = 'ready' GROUP BY 1`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var t string
		var b float64
		if err := rows.Scan(&t, &b); err != nil {
			rows.Close()
			return err
		}
		hls[t] = b
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for t, b := range source {
		ch <- prometheus.MustNewConstMetric(storageDesc, prometheus.GaugeValue, b, t, "source")
		ch <- prometheus.MustNewConstMetric(storageDesc, prometheus.GaugeValue, hls[t], t, "hls")
		ch <- prometheus.MustNewConstMetric(videoSecsDesc, prometheus.GaugeValue, secs[t], t)
		ch <- prometheus.MustNewConstMetric(readySrcDesc, prometheus.GaugeValue, readySrc[t], t)
	}
	return nil
}
