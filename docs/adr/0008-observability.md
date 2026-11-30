# ADR 0008 — Observability: Prometheus metrics, player QoE beacons, Loki via Alloy

- Status: accepted
- Date: 2026-11-30

## Decision
- **Metrics** (Prometheus client_golang): HTTP RED metrics labelled by chi route pattern;
  worker job/rendition durations and outcomes, webhook attempt outcomes; a scrape-time Postgres
  collector for queue depth/age (`river_job`), videos by status, stored bytes (source vs HLS)
  and ready video seconds — the inputs for cost per video hour.
- **QoE from the player** via `navigator.sendBeacon` (text/plain JSON → no CORS preflight,
  survives page unload) to `POST /v1/qoe`, authenticated with the embed token (accepted up to 1 h
  after expiry so the last beacon of a long session counts). Beacons carry *deltas* (startup
  once, watch/rebuffer seconds, stall count, bytes, errors) every 30 s and on page hide; the server
  only adds them to counters, so ratios are computed in PromQL and nothing per-viewer is stored.
  Values are clamped, unknown error types normalised, labels limited to tenant / device class /
  rendition height — bounded cardinality. Stalls caused by seeking are not counted.
- **Logs**: services already log JSON (slog); nginx gets JSON access logs. The HLS log format
  omits the URL path because it contains a valid signed token; elsewhere `$uri` (no query string)
  is logged so embed tokens stay out of logs. Grafana Alloy ships container logs to Loki with
  only `service` and `level` as labels. (Promtail is end-of-life; Alloy is its successor.)
- **Dashboards & alerts**: provisioned Grafana dashboard generated from
  `deploy/observability/grafana/gen_dashboard.py`; Prometheus alert rules encode the pilot criteria
  (failures < 1 % → alert at 5 %/h, avg startup > 2 s, rebuffering > 1 %, fatal player errors,
  backlog, webhook failures, targets down). Alertmanager receiver is a placeholder until a
  channel (Telegram/e-mail) is chosen.

## Consequences
- Pilot numbers come from real viewers' browsers, not synthetic probes; iOS native HLS (no
  hls.js) reports startup/watch/stall but not bytes.
- `/metrics` is not exposed publicly (blocked at nginx); Prometheus scrapes on the internal network.
- QoE beacons are unauthenticated beyond the embed token: a viewer can inflate their own
  tenant's numbers within the clamps; rate limiting (Phase 9) bounds abuse.
