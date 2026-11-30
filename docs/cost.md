# Cost model: disk and traffic per hour of video

All numbers below were **measured on this service's own output** (libx264 `veryfast`, the
ladder in `internal/transcode/ladder.go`) and are tracked live on the Grafana dashboard
("Cost" row). Re-measure with real MyRobo lessons during the pilot: talking-head/screen
recordings compress better than the synthetic test pattern used here, so treat these as an
upper-bound baseline.

## Disk per hour of video

Measured on three 60 s 1920×1080 30 fps sources (`media_storage_bytes` / `renditions.size_bytes`):

| rendition | target video + audio | measured peak (BANDWIDTH) | **disk per video hour** |
|-----------|---------------------|---------------------------|-------------------------|
| 360p | 0.8 + 0.096 Mb/s | 0.92 Mb/s | **0.41 GB** |
| 720p | 2.8 + 0.128 Mb/s | 3.09 Mb/s | **1.29 GB** |
| 1080p | 5.0 + 0.128 Mb/s | 5.12 Mb/s | **2.18 GB** |
| **all HLS** (1080p source) | | | **3.88 GB** |
| 720p source → 360p+720p | | | ≈ 1.70 GB |

Plus the **original upload**, kept for re-encoding (ADR 0004): depends entirely on the
recorder — phone video is typically 4–12 Mb/s (1.8–5.4 GB/h; our test source: 1.80 GB/h).

So a 1080p lesson library costs roughly **6–9 GB of disk per hour of video** (HLS + source),
≈ 4 GB if sources are deleted after transcoding (future option).

Formula (dashboard panels "Disk per hour of video"):
`sum(media_storage_bytes{kind="hls"}) / (sum(media_ready_video_seconds)/3600)` and
`sum(media_ready_source_bytes) / (sum(media_ready_video_seconds)/3600)`.

## Traffic per watched hour

A viewer downloads one rendition at a time (hls.js picks by bandwidth and player size,
`capLevelToPlayerSize`), so egress per **watched** hour ≈ the chosen rendition's bitrate:

| what the viewer plays | egress per watched hour |
|-----------------------|-------------------------|
| 360p (phones, slow links) | ~0.41 GB |
| 720p (typical laptop / embedded 960 px player) | ~1.3 GB |
| 1080p (full screen on a large display) | ~2.2 GB |

Measured live from player beacons: `sum(media_qoe_bytes_total) / (sum(media_qoe_watch_seconds_total)/3600)`
("Traffic per watched hour"), and from nginx logs in Loki ("HLS bytes served by nginx").
In the e2e test sessions (≈15 s watched, mostly 720p) the measured value was 1.45 GB/h — higher
than the bitrate because the player buffers ~30 s ahead and the sessions were short; long
lesson sessions converge to the table above.

## Example: pilot sizing

100 hours of lessons, 1080p sources, 1 000 students × 5 watched hours/month at ~1.3 GB/h:

- disk: 100 h × ~7 GB ≈ **0.7 TB** (+ backups, see Phase 9)
- traffic: 5 000 watched hours × 1.3 GB ≈ **6.5 TB/month** egress

Traffic, not disk, dominates. Levers: cap the default start level at 720p (already capped to
player size), serve from TAS-IX edge nodes (roadmap "later"), and consider dropping 1080p for
screen-recorded lessons.
