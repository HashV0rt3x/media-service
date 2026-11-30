#!/usr/bin/env python3
"""Generates dashboards/media-service.json (run after editing; commit both files)."""

import json
import os

PROM = {"type": "prometheus", "uid": "prometheus"}
LOKI = {"type": "loki", "uid": "loki"}
panels = []
y = 0
pid = 0


def nid():
    global pid
    pid += 1
    return pid


def row(title):
    global y
    panels.append({"type": "row", "title": title, "id": nid(), "collapsed": False,
                   "gridPos": {"h": 1, "w": 24, "x": 0, "y": y}, "panels": []})
    y += 1


def add(p, w, h, x):
    p["id"] = nid()
    p["gridPos"] = {"h": h, "w": w, "x": x, "y": y}
    panels.append(p)


def stat(title, expr, unit, x, w=4, thresholds=None, desc=""):
    steps = [{"color": "green", "value": None}]
    if thresholds:
        steps += [{"color": c, "value": v} for v, c in thresholds]
    add({"type": "stat", "title": title, "description": desc, "datasource": PROM,
         "targets": [{"refId": "A", "expr": expr, "datasource": PROM}],
         "fieldConfig": {"defaults": {"unit": unit, "decimals": 2, "noValue": "no data yet",
                                      "thresholds": {"mode": "absolute", "steps": steps}}, "overrides": []},
         "options": {"reduceOptions": {"calcs": ["lastNotNull"], "fields": "", "values": False},
                     "colorMode": "background", "graphMode": "area", "textMode": "auto"}}, w, 5, x)


def ts(title, targets, unit, x, w=12, h=8, ds=PROM, desc=""):
    add({"type": "timeseries", "title": title, "description": desc, "datasource": ds,
         "targets": [{"refId": chr(65 + i), "expr": e, "legendFormat": l, "datasource": ds} for i, (e, l) in enumerate(targets)],
         "fieldConfig": {"defaults": {"unit": unit, "custom": {"lineWidth": 2, "fillOpacity": 10}}, "overrides": []},
         "options": {"legend": {"displayMode": "list", "placement": "bottom"}, "tooltip": {"mode": "multi"}}}, w, h, x)


def advance(h):
    global y
    y += h


# ---- pilot criteria ---------------------------------------------------------------------
row("Pilot criteria (targets from the roadmap)")
stat("Processing failure rate (24h)",
     '(sum(increase(media_transcode_jobs_total{outcome=~"failed|invalid_input"}[24h])) or vector(0)) / '
     'clamp_min(sum(increase(media_transcode_jobs_total{outcome=~"success|failed|invalid_input"}[24h])), 1)',
     "percentunit", 0, thresholds=[(0.01, "red")], desc="Target < 1 %")
stat("Avg startup time (1h)",
     "sum(rate(media_qoe_startup_seconds_sum[1h])) / clamp_min(sum(rate(media_qoe_startup_seconds_count[1h])), 1e-9)",
     "s", 4, thresholds=[(2, "red")], desc="Target < 2 s")
stat("Rebuffering ratio (1h)",
     "(sum(rate(media_qoe_rebuffer_seconds_total[1h])) or vector(0)) / clamp_min(sum(rate(media_qoe_watch_seconds_total[1h])) + "
     "(sum(rate(media_qoe_rebuffer_seconds_total[1h])) or vector(0)), 1e-9)",
     "percentunit", 8, thresholds=[(0.01, "red")], desc="Target < 1 %")
stat("Fatal player errors (1h)", 'sum(increase(media_qoe_errors_total{fatal="true"}[1h])) or vector(0)', "short", 12,
     thresholds=[(1, "orange"), (10, "red")])
stat("Concurrent viewers (5m)", "sum(rate(media_qoe_watch_seconds_total[5m])) or vector(0)", "short", 16,
     desc="Seconds watched per second = viewers currently playing")
stat("Firing alerts", 'count(ALERTS{alertstate="firing"}) or vector(0)', "short", 20, thresholds=[(1, "red")])
advance(5)

# ---- playback ---------------------------------------------------------------------------
row("Playback quality (player beacons)")
ts("Startup time", [
    ("histogram_quantile(0.5, sum by (le) (rate(media_qoe_startup_seconds_bucket[10m])))", "p50"),
    ("histogram_quantile(0.95, sum by (le) (rate(media_qoe_startup_seconds_bucket[10m])))", "p95"),
    ("sum(rate(media_qoe_startup_seconds_sum[10m])) / clamp_min(sum(rate(media_qoe_startup_seconds_count[10m])), 1e-9)", "avg")],
   "s", 0)
ts("Rebuffering ratio by device", [
    ("(sum by (device) (rate(media_qoe_rebuffer_seconds_total[10m])) or 0 * sum by (device) (rate(media_qoe_watch_seconds_total[10m]))) / "
     "clamp_min(sum by (device) (rate(media_qoe_watch_seconds_total[10m])), 1e-9)", "{{device}}")], "percentunit", 12)
advance(8)
ts("Viewers by rendition (watch seconds per second)", [
    ("sum by (height) (rate(media_qoe_watch_seconds_total[5m]))", "{{height}}p")], "short", 0, w=8)
ts("Player errors", [("sum by (type, fatal) (rate(media_qoe_errors_total[5m])) * 60 or vector(0)", "{{type}} fatal={{fatal}}")], "short", 8, w=8,
   desc="errors per minute")
ts("Delivered bandwidth (player-reported)", [("sum(rate(media_qoe_bytes_total[5m])) * 8", "bits/s")], "bps", 16, w=8)
advance(8)

# ---- processing -------------------------------------------------------------------------
row("Uploads & processing")
ts("Rendition transcode time", [
    ("histogram_quantile(0.5, sum by (le, rendition) (rate(media_transcode_rendition_duration_seconds_bucket[30m])))", "p50 {{rendition}}"),
    ("histogram_quantile(0.95, sum by (le, rendition) (rate(media_transcode_rendition_duration_seconds_bucket[30m])))", "p95 {{rendition}}")],
   "s", 0, w=8)
ts("Transcode jobs by outcome", [("sum by (outcome) (increase(media_transcode_jobs_total[5m]))", "{{outcome}}")], "short", 8, w=8)
ts("Queue length", [("sum by (queue, state) (media_queue_jobs)", "{{queue}} {{state}}"),
                    ("max by (queue) (media_queue_oldest_available_seconds)", "oldest waiting (s) {{queue}}")], "short", 16, w=8)
advance(8)
ts("Videos by status", [("sum by (status) (media_videos)", "{{status}}")], "short", 0, w=8)
ts("Webhook delivery attempts", [("sum by (outcome) (increase(media_webhook_attempts_total[5m]))", "{{outcome}}")], "short", 8, w=8)
ts("Uploads (tus PATCH) and API requests", [
    ('sum by (code) (rate(http_requests_total{job="api",route=~"/v1/uploads/.*"}[5m]))', "uploads {{code}}"),
    ('sum by (code) (rate(http_requests_total{job="api",route!~"/v1/uploads/.*|/metrics|/healthz|/readyz"}[5m]))', "api {{code}}")],
   "reqps", 16, w=8)
advance(8)

# ---- service health ---------------------------------------------------------------------
row("Service health")
ts("Targets up", [('up{job=~"api|worker|loki|alertmanager"}', "{{job}}")], "short", 0, w=8)
ts("API 5xx ratio", [('(sum(rate(http_requests_total{job="api",code=~"5.."}[5m])) or vector(0)) / clamp_min(sum(rate(http_requests_total{job="api"}[5m])), 1e-9)', "5xx")],
   "percentunit", 8, w=8)
ts("API latency p95 by route", [('histogram_quantile(0.95, sum by (le, route) (rate(http_request_duration_seconds_bucket{job="api"}[5m])))', "{{route}}")],
   "s", 16, w=8)
advance(8)

# ---- cost -------------------------------------------------------------------------------
row("Cost (see docs/cost.md)")
stat("Disk per hour of video (HLS)",
     'sum(media_storage_bytes{kind="hls"}) / clamp_min(sum(media_ready_video_seconds) / 3600, 1e-9)', "bytes", 0, w=6)
stat("Disk per hour of video (source)",
     'sum(media_ready_source_bytes) / clamp_min(sum(media_ready_video_seconds) / 3600, 1e-9)', "bytes", 6, w=6)
stat("Traffic per watched hour (24h)",
     "sum(increase(media_qoe_bytes_total[24h])) / clamp_min(sum(increase(media_qoe_watch_seconds_total[24h])) / 3600, 1e-9)",
     "bytes", 12, w=6)
stat("Total stored", "sum(media_storage_bytes)", "bytes", 18, w=6)
advance(5)
ts("HLS bytes served by nginx (Loki)", [
    ('sum(sum_over_time({service="nginx"} | json | kind="hls" | unwrap bytes_sent [5m]))', "bytes / 5m")],
   "bytes", 0, w=12, ds=LOKI)
ts("HLS requests by status (Loki)", [
    ('sum by (status) (count_over_time({service="nginx"} | json | kind="hls" [5m]))', "{{status}}")],
   "short", 12, w=12, ds=LOKI)
advance(8)

# ---- logs -------------------------------------------------------------------------------
row("Logs")
add({"type": "logs", "title": "Warnings and errors (api, worker)", "datasource": LOKI,
     "targets": [{"refId": "A", "expr": '{service=~"api|worker", level=~"WARN|ERROR"}', "datasource": LOKI}],
     "options": {"showTime": True, "wrapLogMessage": True, "sortOrder": "Descending"}}, 24, 10, 0)

dash = {
    "uid": "media-service-pilot",
    "title": "media-service — pilot",
    "tags": ["media-service"],
    "timezone": "browser",
    "schemaVersion": 41,
    "version": 1,
    "refresh": "30s",
    "time": {"from": "now-6h", "to": "now"},
    "panels": panels,
    "templating": {"list": []},
    "annotations": {"list": []},
}
out = os.path.join(os.path.dirname(os.path.abspath(__file__)), "dashboards", "media-service.json")
with open(out, "w", encoding="utf-8") as f:
    json.dump(dash, f, indent=1)
    f.write("\n")
print(f"wrote {out} ({len(panels)} panels)")
