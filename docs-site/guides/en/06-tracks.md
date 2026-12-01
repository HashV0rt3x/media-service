# Audio languages and subtitles {#tracks}

One video can play in several audio languages and with subtitles. Adding or changing a language never re-encodes the video.

## Subtitles

```curl ref=native.addSubtitle
```

- Formats: SRT and WebVTT, up to 2 MiB.
- Encodings are detected: UTF-8, UTF-8 BOM, UTF-16, Windows-1251 (Russian). Uzbek letters (oʻ, gʻ, ʼ) are kept.
- Safety: only `b`, `i`, `u` tags stay in the text; a file that cannot be parsed is refused with the line number.
- Changes: language, label, time offset (`offset_ms`), default, forced.

```curl ref=native.updateSubtitle
```

```curl ref=native.listTracks
```

## Extra audio language

Upload an audio file (or a video file whose audio is used) with tus. Its duration must match the video within ±1 second.

```curl ref=native.createAudioTrack
```

```curl ref=audio.tusCreate
```

```curl ref=audio.tusPatch
```

```curl ref=native.updateAudioTrack
```

## Kinescope-compatible API

Subtitles are added with `POST /v1/videos/{video_id}/subtitles` (multipart: `language`, `description`, `file`); their order changes with `PATCH …/subtitles/reorder`.

```curl ref=compat.addSubtitle
```

```curl ref=compat.reorderSubtitles
```
