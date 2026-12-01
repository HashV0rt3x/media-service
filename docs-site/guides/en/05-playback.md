# Playback {#playback}

## Playback tokens and TTL

`POST /v1/videos/{id}/playback-token` — once per page view. `ttl_seconds` defaults to 4 hours, at most 24 hours. `embed_url` and `hls_url` work until then; media files are delivered through signed, expiring links.

```curl ref=native.embedPage
```

## Iframe parameters

The player page (`embed_url`, or `{{PLAYER}}/embed/VIDEO_ID` in Kinescope-compatible mode) accepts:

| Parameter | Value | Meaning |
|---|---|---|
| `autoplay` | `1`/`0` | Start automatically (may start muted) |
| `muted`, `loop`, `playsinline` | `1`/`0` | Muted, loop, inline playback on mobile |
| `controls` | `1`/`0` | Show the control bar |
| `t` | seconds | Start position |
| `seek`, `duration` | seconds | A fragment: `duration` seconds from `seek` |
| `quality` | `auto`, `720` | Quality |
| `texttrack` | `1` or a language | Subtitles on (`uz`, `ru`) |
| `audiotrack` | language | Audio language |
| `no_poster` | `1` | Hide the poster |
| `title` | `1` | Show the title |
| `background` | `1` | Background mode: no controls, muted, looping |
| `watermark` | text | Watermark text in token-less mode |
| `enableIframeApi` | — | For the IFrame JS API |

## IFrame JS API

Control the player from JavaScript. Load the script from the player host:

```html
<div id="player"></div>
<script>
  window.onKinescopeIframeAPIReady = function (playerFactory) {
    playerFactory.create("player", {
      url: "{{PLAYER}}/VIDEO_ID",
      size: { width: "100%", height: 480 },
      behavior: { autoPlay: false, muted: true }
    }).then(function (player) {
      player.on(player.Events.Playing, function () { console.log("playing"); });
      player.on(player.Events.TimeUpdate, function (e) { console.log(e.data.currentTime); });
      player.on(player.Events.Ended, function () { console.log("ended"); });
      return player.play();
    });
  };
</script>
<script src="{{PLAYER}}/latest/iframe.player.js"></script>
```

Methods (all return Promises): `play`, `pause`, `stop`, `seekTo(seconds)`, `isPaused`, `isEnded`, `getCurrentTime`, `getDuration`, `getPlaybackRate`, `setPlaybackRate`, `mute`, `unmute`, `isMuted`, `getVolume`, `setVolume(0..1)`, `getVideoQualityList`, `getVideoQuality`, `setVideoQuality`, `enableTextTrack(language)`, `disableTextTrack`, `isFullscreen`, `setFullscreen`, `getPlaylistItem`, `destroy`.

Events (`player.Events.*`): `Loaded`, `Play`, `Playing`, `Pause`, `Ended`, `TimeUpdate`, `Waiting`, `Progress`, `DurationChange`, `VolumeChange`, `PlaybackRateChange`, `Seeked`, `QualityChanged`, `SizeChanged`, `FullscreenChange`, `Error`, `Destroy`. To connect existing iframes automatically, add `?auto` to the script URL and `?enableIframeApi` to the iframe URL.

## HLS link

`hls_url` (native API) and `hls_link` (Kinescope-compatible) are HLS master playlists for your own player. They are signed and short-lived. With the company setting "stable hls_link", `hls_link` never changes and redirects to a freshly signed link on every request — anyone who has such a link can play the video.

## Domain restrictions and watermark

- The player opens only in pages on the company's allowed domains (`frame-ancestors`). Domains are managed in the admin panel or with `POST /v1/privacy-domains` (Kinescope-compatible API).
- The moving watermark shows the `viewer_id`, so a recording can be traced to the viewer who leaked it. The company logo can also be burned into the video.

## Token-less mode (Kinescope-compatible)

When a platform administrator enables it for your company, `embed_link`/`play_link` work without a token:

| Privacy | Direct link | Iframe on an allowed domain | Iframe elsewhere |
|---|---|---|---|
| `anywhere` | plays | plays | plays |
| domain list | no | plays | no |
| `nowhere` | no | no | no |

> Trade-offs: a token-less view has no known viewer — the watermark shows only the company name, so a recording cannot be traced to a viewer. Domain lists are checked with the browser's `Referer` header, so your pages must not send `Referrer-Policy: no-referrer`. Prefer the signed `embed_url` for private lessons.
