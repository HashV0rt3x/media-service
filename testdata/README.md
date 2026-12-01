# testdata

Small sample inputs for transcoding tests (generated with ffmpeg `testsrc2` + `sine`):

| file | what it exercises |
|------|-------------------|
| `sample_720p.mp4` | 1280×720 landscape, audio → 360p + 720p |
| `sample_1080p.mp4` | 1920×1080 landscape, audio → 360p + 720p + 1080p |
| `sample_vertical.mp4` | 1080×1920 portrait pixels → 360×640 … 1080×1920 |
| `sample_rotated_phone.mov` | 1280×720 pixels with a 90° display matrix (how phones store portrait) → treated as 720×1280 |
| `sample_small_noaudio.mp4` | 480×270, no audio → single 360p-rung rendition at source size (no upscale) |
| `corrupt.mp4` | random bytes → `failed` |
| `truncated.mp4` | first 30 KB of a valid MP4 (no moov) → `failed` |
| `malicious_playlist.mp4` | an HLS playlist pointing at `file:///etc/passwd` → rejected (demuxer whitelist) |
| `sample_multilang.mp4` | 640×360, 8 s, two audio streams (`uzb` default 440 Hz, `rus` 660 Hz) and an English `mov_text` subtitle → two alternate audio renditions + one subtitle track (Phase 13) |
| `sample_subs.mkv` | 640×360, 6 s, one `eng` audio, an Uzbek SRT stream (oʻ/gʻ/ʼ and a `<script>` tag) and a Russian ASS stream → two sanitised subtitle tracks |
| `audio_8s.m4a` | 8.3 s AAC tone: an extra audio language for an 8 s video (within ±1 s) |
| `audio_12s.m4a` | 12 s AAC tone: rejected for an 8 s video (duration mismatch) |

Phase 13 files were made with `libopenh264` (the host ffmpeg has no libx264); ffmpeg cannot encode
bitmap (PGS/VobSub) subtitles from text, so the "image-based subtitles are ignored" path is covered
by a unit test on ffprobe output instead of a fixture.
