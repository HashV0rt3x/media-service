# ADR 0012 — Multi-language audio and subtitles

- Status: accepted
- Date: 2026-12-01

## Context
Pilot courses are recorded once and published for Uzbek and Russian speakers: some sources carry
two audio languages, many lessons come with SRT files from translators (often saved by Windows
tools in Windows-1251 or UTF-16), and content teams upload whole folders. Until now every video
rendition carried exactly one audio stream and there were no subtitles. Re-transcoding a video to
change a language is not acceptable (cost, time, and the risk of breaking a published lesson).

## Decision

### Packaging: video once, every audio language once
- New transcodes publish **video renditions without audio** and **one AAC-LC 128 kb/s stereo HLS
  rendition per audio language** (`audio/<dir>/`), linked from the master playlist with
  `EXT-X-MEDIA TYPE=AUDIO,GROUP-ID="aud"`; every variant references the group (`AUDIO="aud"`,
  `CODECS="avc1…,mp4a.40.2"`, bandwidth including the largest audio rendition). Audio streams are
  encoded before the first video rendition, so "fast publish" still has sound.
- Videos transcoded before this phase keep their muxed audio (`videos.audio_layout = 'muxed'`).
  They get subtitles; extra audio languages need one re-transcode (explicit error). We chose this
  over remuxing old renditions in place because their segments are cached `immutable` for a year.
- Subtitles are **segmented WebVTT** (`subs/<dir>/index.m3u8`, 30-second `seg_NNNNN.vtt`,
  `EXT-X-MEDIA TYPE=SUBTITLES`), the form hls.js and Safari/iOS native playback both understand.
  Cue times are absolute (no `X-TIMESTAMP-MAP`), which matches our fMP4 timeline starting at 0.
- Every new or changed track gets a **fresh random directory** (`a…`/`s…` + 12 base-36 chars);
  only the master playlist (cached 10 s) is rewritten. Replaced directories are recorded in
  `track_garbage` and deleted by the maintenance job after one hour. nginx only serves those
  name patterns (plus `.vtt` as `text/vtt`).
- Changing tracks never enqueues a transcode. Uploaded audio goes through its own `audio_track`
  job (ffprobe, ±1 s duration check against the video, one AAC encode).

### Data and concurrency
- `audio_tracks` / `subtitle_tracks` reference `(tenant_id, video_id)` → a track can never point at
  another tenant's video. One default per video and kind (partial unique index), unique labels per
  video and kind (they are the `NAME` in the playlist), language `xx` or `und`.
- The canonical, sanitised WebVTT of a subtitle track (before the offset) is stored in the database;
  published segments are derived from it, so offsets are absolute and re-appliable.
- All track changes and master playlist writes of one video run under a transaction-scoped
  advisory lock (`pg_advisory_xact_lock`), in the api and the worker alike, so they cannot
  overwrite each other's master playlist. Each change publishes `video.tracks_updated` in the
  same transaction.

### Subtitle input
- Encoding detection order: BOM (UTF-8, UTF-16 LE/BE), BOM-less UTF-16 (zero bytes), valid UTF-8,
  otherwise **Windows-1251** (the common legacy encoding in Uzbekistan; its table is vendored —
  `golang.org/x/text` is not an approved dependency). A Latin-only Windows-1252 file would be read
  as 1251; its ASCII and the Uzbek apostrophes (‘ ’, same bytes in both) are unaffected.
- Parsers for SRT (lenient about digits and separators) and WebVTT (NOTE/STYLE/REGION skipped,
  cue settings dropped) report the **line number** of the first error.
- Cue text: only balanced `<b>`, `<i>`, `<u>` survive; all other tags (and the content of
  `script`/`style`) are removed, character references decoded and `& < >` re-escaped, control
  characters dropped. The player additionally builds cue DOM with the browser's
  `getCueAsHTML()` — never `innerHTML`.

### API, admin, roles
- `GET/POST/PATCH/PUT/DELETE` under `/v1/videos/{id}/tracks|subtitles|audio-tracks` (see
  `docs/tracks.md`). Extra audio files use the existing tus endpoint with an upload token whose
  claims carry the **track ID**: the upload ID is the track ID, the size must match, and the token
  reaches nothing else.
- Admin: a "Til va subtitrlar" tab on the video page; every change needs the `edit` permission
  (viewers read), the video is checked against the session's scope and the track against the
  video (404), every action is audited with the video's tenant. Subtitle forms work without
  JavaScript; parse errors re-render the tab with the line number.
- Folder upload matches sidecars in the browser (`<name>.<lang>.srt|vtt|m4a|…` next to
  `<name>.<video ext>`); the server applies the same validation as for any other upload.

### Player
- Audio and subtitle menu buttons (`aria-haspopup="menu"`, `menuitemradio`, arrows/Home/End/
  Escape/Tab), labels from the playlist `NAME`. Choice order: the viewer's stored choice
  (`localStorage`, wrapped in try/catch), the browser's languages, the video's default. Forced
  subtitles follow the audio language while subtitles are off.
- Cues are drawn in an overlay above the watermark (z-index 3 vs 2) — also inside the iPhone
  pseudo fullscreen, where native cue rendering would be hidden behind our own fullscreen.
- CSP: `media-src` gains `data:` because hls.js 1.7 creates `<track src="data:,WEBVTT">`
  elements; scripts and styles stay `'self'` only.

## Consequences
- Storage: one more AAC rendition per extra language (≈1 MB per minute), no extra video.
- Old (muxed) videos need one re-transcode before an extra audio language can be added.
- Image-based subtitles would need OCR; they are reported, not converted.
- In the headless test container Firefox has no audio device, so the audible tone change is
  verified in Chrome and WebKit; Firefox is verified at the buffer level (the audio
  `SourceBuffer` is fed from the new rendition after the switch).
- Playwright's WebKit plays HLS through hls.js (MSE); Safari's native HLS path (real iPhones) is
  covered by the same playlist format but not by an automated test.
