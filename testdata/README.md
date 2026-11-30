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
