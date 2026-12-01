# Audio languages and subtitles

A video can have several audio languages and any number of subtitle tracks. The player shows an
audio menu and a subtitle (CC) menu, labelled with each track's name (by default the language's
own name: Oʻzbekcha, Русский, English). **None of this re-transcodes the video**: adding or
changing a track only rewrites the master playlist and the changed track.

All endpoints take the tenant's API key (`Authorization: Bearer msk_…`). Another tenant's video or
track always answers `404`. Languages are ISO 639-1 codes (`uz`, `ru`, `en`, `kk`, `tg`, `ky`, `tr`,
…); three-letter codes (`uzb`, `rus`) and tags like `en-US` are accepted and normalised. `und`
means "not known".

## Where tracks come from

- **The source file.** Every audio stream is kept and encoded once to AAC (the language comes
  from the file's tags; untagged streams get `und` — set the language later). Text subtitle
  streams (SubRip, mov_text, WebVTT, ASS) are extracted. Image-based subtitles (PGS, VobSub)
  cannot be converted to text; they are listed in `ignored_streams` with the reason.
- **Uploads**: subtitle files (`POST …/subtitles`) and extra audio languages (`POST
  …/audio-tracks`, then a resumable upload).
- **Folder upload in the admin panel**: `lesson1.mp4` + `lesson1.uz.srt`, `lesson1.ru.vtt`,
  `lesson1.ru.m4a` in the same folder are attached automatically.

## Listing

```
GET /v1/videos/{id}/tracks
→ 200 {"video_id": "…", "audio_layout": "demuxed",
       "audio": [{"id","language","language_name","label","source","status","error","default","duration_seconds","created_at"}],
       "subtitles": [{"id","language","language_name","label","source","default","forced","offset_ms","cues","published","created_at"}],
       "ignored_streams": [{"kind":"subtitle","index":2,"codec":"hdmv_pgs_subtitle","language":"ru","reason":"…"}]}
```

`audio_layout` is `muxed` for videos transcoded before multi-language audio existed: they accept
subtitles, but extra audio languages need one re-transcode (the API answers `409 legacy_audio`).

## Subtitles

SRT or WebVTT, at most 2 MiB. The encoding is detected (UTF-8, UTF-8 with BOM, UTF-16 LE/BE,
Windows-1251) and stored as UTF-8; Uzbek letters (oʻ, gʻ, ʼ) are kept. Cue text keeps only `<b>`,
`<i>` and `<u>`; every other tag is removed and the text is escaped. A file that cannot be parsed
is rejected with the line number: `400 {"error":{"code":"invalid_subtitle","message":"file: line 6: expected a timestamp line like 00:00:01,000 --> 00:00:04,000"}}`.

```
# multipart (fields: language, label, default, forced, offset_ms)
curl -H "Authorization: Bearer $KEY" -F language=uz -F file=@lesson1.uz.srt \
     https://media.example.uz/v1/videos/$VIDEO/subtitles
# or the raw file with the fields as query parameters
curl -H "Authorization: Bearer $KEY" -H "Content-Type: application/x-subrip" --data-binary @lesson1.ru.srt \
     "https://media.example.uz/v1/videos/$VIDEO/subtitles?language=ru&offset_ms=-500"
→ 201 {"id": "…", "label": "Русский", "published": true, …}
```

- `PATCH /v1/videos/{id}/subtitles/{sid}` `{"language","label","offset_ms","default","forced"}` (any
  subset). `offset_ms` (±600000) shifts all cues on the server: positive shows them later.
  `default` turns the track on when a viewer has not chosen; at most one is the default. `forced`
  marks a track that only translates foreign-language lines (shown automatically when its
  language matches the audio and subtitles are off).
- `PUT /v1/videos/{id}/subtitles/{sid}/file` replaces the text (same body formats; name, offset
  and flags stay).
- `DELETE /v1/videos/{id}/subtitles/{sid}` → `204`.

Subtitles can be added right after creating the video; they are published once the video's
duration is known (`published: false` until then).

## Extra audio languages

```
POST /v1/videos/{id}/audio-tracks {"language": "ru", "label": "", "size_bytes": 31234567, "default": false}
→ 201 {"audio_track": {"id": "…", "status": "pending", …},
       "upload": {"protocol": "tus", "url": "https://media.example.uz/v1/uploads/", "token": "mut.…",
                  "metadata": {"track_id": "…"}}}
```

Upload the file with tus exactly like a video (the token only works for this track; send the
`metadata`). Any audio file (M4A, MP3, WAV, FLAC, Ogg/Opus) or a video file whose audio should
be used is accepted. The worker checks it with ffprobe: its duration must match the video's within
**±1 second**, otherwise the track becomes `failed` with a clear `error`, e.g. "the audio is 12s long
but the video is 8s; they may differ by at most 1 second". A good file is encoded once to AAC and
becomes `ready`; a `video.tracks_updated` webhook follows either way.

- `PATCH /v1/videos/{id}/audio-tracks/{aid}` `{"language","label","default": true}` — set the
  language of an untagged stream, rename, or make a track the default.
- `DELETE /v1/videos/{id}/audio-tracks/{aid}` → `204` (if it was the default, the first remaining
  track becomes the default).

## In the player

The embed player chooses, in this order: the viewer's earlier choice (remembered in the browser),
a track in the browser's language, the video's default. Subtitles stay off unless the viewer turned
them on before or the video has a default subtitle track. Subtitles are drawn above the moving
watermark and also in the iPhone fullscreen.
