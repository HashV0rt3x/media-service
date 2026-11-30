// Load test: many concurrent viewers + several parallel uploads.
//
//   docker run --rm --network host -v $PWD/deploy/loadtest:/lt -v $PWD/testdata:/data:ro \
//     -e MEDIA_API_KEY -e MEDIA_VIDEO_ID -e VIEWERS=200 grafana/k6:1.8.3 run /lt/k6.js
//
// Viewers behave like the player: embed page, master + 720p playlist, init segment, then one
// 4 s segment every 4 s (real time), and a QoE beacon at the end. Uploaders create a video and
// upload a small real MP4 with tus (it is then transcoded, loading the worker too).

import http from "k6/http";
import encoding from "k6/encoding";
import { check, sleep } from "k6";
import { Trend, Counter } from "k6/metrics";

const BASE = __ENV.MEDIA_BASE_URL || "http://localhost:8000";
const KEY = __ENV.MEDIA_API_KEY;
const VIDEO = __ENV.MEDIA_VIDEO_ID;
const VIEWERS = parseInt(__ENV.VIEWERS || "200", 10);
const UPLOADERS = parseInt(__ENV.UPLOADERS || "4", 10);
const HOLD = __ENV.HOLD || "2m";
const RENDITION = __ENV.RENDITION || "720p";
const UPLOAD_FILE = open(__ENV.UPLOAD_FILE || "/data/sample_720p.mp4", "b");

const segmentTTFB = new Trend("segment_ttfb", true);
const segmentTime = new Trend("segment_download", true);
const segmentsServed = new Counter("segments_served");
const uploadsDone = new Counter("uploads_done");

export const options = {
  scenarios: {
    viewers: {
      executor: "ramping-vus", exec: "viewer", startVUs: 0,
      stages: [{ duration: "30s", target: VIEWERS }, { duration: HOLD, target: VIEWERS }, { duration: "15s", target: 0 }],
      gracefulRampDown: "70s",
    },
    uploaders: { executor: "constant-vus", exec: "uploader", vus: UPLOADERS, duration: "2m30s" },
  },
  thresholds: {
    "http_req_failed{scenario:viewers}": ["rate<0.01"],
    "http_req_failed{scenario:uploaders}": ["rate<0.01"],
    "segment_ttfb": ["p(95)<500"],
    "segment_download": ["p(95)<2000"],
    "checks": ["rate>0.99"],
  },
  summaryTrendStats: ["avg", "med", "p(95)", "p(99)", "max"],
};

const auth = { headers: { Authorization: `Bearer ${KEY}`, "Content-Type": "application/json" } };

// One playback token per viewer slot, issued like the LMS would (paced under the per-key limit).
export function setup() {
  const tokens = [];
  for (let i = 0; i < VIEWERS; i++) {
    const r = http.post(`${BASE}/v1/videos/${VIDEO}/playback-token`, JSON.stringify({ viewer_id: `load-${i}` }), auth);
    check(r, { "playback token 201": (x) => x.status === 201 });
    tokens.push(r.json());
    sleep(0.03);
  }
  return { tokens };
}

export function viewer(data) {
  const t = data.tokens[(__VU - 1) % data.tokens.length];
  const embedToken = decodeURIComponent(t.embed_url.split("token=")[1]);
  const page = http.get(t.embed_url.replace(/^https?:\/\/[^/]+/, BASE), { tags: { name: "embed" } });
  check(page, { "embed 200": (r) => r.status === 200 });
  const base = t.hls_url.replace(/^https?:\/\/[^/]+/, BASE).replace(/\/master\.m3u8$/, "");
  const master = http.get(`${base}/master.m3u8`, { tags: { name: "master" } });
  check(master, { "master 200": (r) => r.status === 200 });
  const pl = http.get(`${base}/${RENDITION}/index.m3u8`, { tags: { name: "playlist" } });
  check(pl, { "playlist 200": (r) => r.status === 200 });
  http.get(`${base}/${RENDITION}/init.mp4`, { tags: { name: "init" } });
  const segs = (pl.body || "").split("\n").filter((l) => l.startsWith("seg_"));
  let watched = 0;
  for (const s of segs) {
    const r = http.get(`${base}/${RENDITION}/${s}`, { tags: { name: "segment" }, responseType: "none" });
    check(r, { "segment 200": (x) => x.status === 200 });
    segmentTTFB.add(r.timings.waiting);
    segmentTime.add(r.timings.duration);
    segmentsServed.add(1);
    sleep(4); // real-time playback
    watched += 4;
  }
  const beacon = http.post(`${BASE}/v1/qoe`, JSON.stringify({ token: embedToken, startup_ms: 300, watch_s: watched, bytes: 0, height: 720 }),
    { headers: { "Content-Type": "text/plain" }, tags: { name: "qoe" } });
  check(beacon, { "qoe 204": (r) => r.status === 204 });
}

export function uploader() {
  const c = http.post(`${BASE}/v1/videos`, JSON.stringify({ title: `load upload ${__VU}-${__ITER}`, size_bytes: UPLOAD_FILE.byteLength }), auth);
  if (!check(c, { "create video 201": (r) => r.status === 201 })) { sleep(5); return; }
  const v = c.json();
  const tusHeaders = { Authorization: `Bearer ${v.upload.token}`, "Tus-Resumable": "1.0.0" };
  const created = http.post(v.upload.url.replace(/^https?:\/\/[^/]+/, BASE), null, {
    headers: Object.assign({ "Upload-Length": String(UPLOAD_FILE.byteLength), "Upload-Metadata": `video_id ${encoding.b64encode(v.video.id)}` }, tusHeaders),
    tags: { name: "tus create" },
  });
  if (!check(created, { "tus create 201": (r) => r.status === 201 })) { sleep(5); return; }
  const loc = created.headers["Location"].replace(/^https?:\/\/[^/]+/, BASE);
  const patch = http.patch(loc, UPLOAD_FILE, {
    headers: Object.assign({ "Upload-Offset": "0", "Content-Type": "application/offset+octet-stream" }, tusHeaders),
    tags: { name: "tus patch" },
  });
  if (check(patch, { "tus patch 204": (r) => r.status === 204 })) uploadsDone.add(1);
  sleep(10);
}

