# Uploads {#uploads}

## tus — resumable uploads

The native API uses [tus 1.0.0](https://tus.io/protocols/resumable-upload). Use `upload.url`, `upload.token` and `upload.metadata` from the `POST /v1/videos` answer.

1. `POST /v1/uploads/` with `Upload-Length` (bytes) and `Upload-Metadata: video_id <base64>`. The `Location` header of the answer is the upload URL.
2. `PATCH <Location>` — send the file, or a part of it, with `Upload-Offset`.
3. After an interruption: `HEAD <Location>` returns the current `Upload-Offset`; continue from there.

```curl ref=native.tusHead
```

For browser uploads [tus-js-client](https://github.com/tus/tus-js-client) works well; get the `upload.token` from your server, never the API key.

Large files: send them in chunks (`chunkSize: 32 * 1024 * 1024`) and let the client retry with growing delays (`retryDelays: [0, 1000, 2000, 4000, 8000, 16000, 30000, 30000]`). Only one PATCH per upload at a time. A chunk that broke off is resumed from the server's offset; a PATCH that repeats bytes the server already has is accepted from the stored offset instead of failing with `409`.

## Single request (Kinescope-compatible)

```curl ref=compat.uploadVideo
```

Convenient for small files. For large files use `/v2/init` + tus:

```curl ref=compat.uploadInit
```

```curl ref=compat.uploadTusHead
```

```curl ref=compat.uploadTusPatch
```

Without `filesize`, the returned endpoint accepts the file in one `POST`:

```curl ref=compat.initPlain
```

```curl ref=compat.uploadSendFile
```

## Upload by URL

```curl ref=compat.uploadByURL
```

Direct file links only (http/https, public internet address). YouTube and other page links are refused (`501`). The download runs in the background; the status is `pending`, then the usual steps.

## Folder upload and naming rules

The admin panel can upload a whole folder. Sub-folders are kept and the video title is the file name. Extra files with the same name are attached automatically:

| File | What happens |
|---|---|
| `lesson1.mp4` | a video |
| `lesson1.uz.srt`, `lesson1.ru.vtt` | subtitles of that video (the language is the code in the name) |
| `lesson1.ru.m4a` | an extra audio language |
| other files | listed as "skipped", with the reason |

Language codes: ISO 639-1 (`uz`, `ru`, `en`, `kk`, `tg`, `ky`, `tr` and others).

## Limits

- File size, duration and total storage are set per company (typically 5 GiB, 4 hours). Above them: `413` or `403 quota_exceeded`.
- Every file is checked with `ffprobe`; a file that is not a video ends in `video.failed` with `failure_reason`.
- Accepted formats: MP4, MOV, MKV, WebM and other common containers (H.264, H.265, VP9, AV1 and more).
