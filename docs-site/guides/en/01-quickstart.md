# Quick start {#quickstart}

Six steps to upload a video and show it on your site. Every example runs as is: enter test values in the "Try it" fields above, or replace `YOUR_API_KEY` and `media.example.com` in the example.

## 1. Get an API key

A company administrator creates a key on the **API keys** page of the admin panel. The key is shown once; keep it in your server's secret settings.

## 2. Create a video

```curl ref=native.createVideo
```

`video.id` in the answer identifies the video; `upload.token` allows one upload of this video's file.

## 3. Upload the file (tus)

Start the upload, then send the file. If the connection drops, a `HEAD` request tells you where to continue.

```curl ref=native.tusCreate
```

```curl ref=native.tusPatch
```

## 4. Wait until it is ready

Best: a [webhook](#en-webhooks) — `video.partial_ready` arrives when the first quality plays, `video.ready` when all are done. Or poll the status (not more often than every 5 seconds):

```curl ref=native.getVideo
```

## 5. Get a playback token

Each time a viewer opens your page, your server gets short-lived signed links. `viewer_id` is shown in the moving watermark.

```curl ref=native.createPlaybackToken
```

## 6. Embed it

Put `embed_url` into an iframe:

```html
<iframe src="EMBED_URL" width="960" height="540" allow="autoplay; fullscreen; picture-in-picture; encrypted-media" allowfullscreen></iframe>
```

The player opens only on your company's allowed domains (`frame-ancestors`).
