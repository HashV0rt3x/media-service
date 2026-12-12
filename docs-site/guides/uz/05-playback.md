# Ijro {#playback}

## Playback tokenlar va muddati

`POST /v1/videos/{id}/playback-token` — har bir sahifa ochilishi uchun. `ttl_seconds` standart 4 soat, eng ko'pi 24 soat. Javobdagi `embed_url` va `hls_url` shu muddatgacha ishlaydi; video fayllari imzolangan va muddati tugaydigan havolalar orqali beriladi. Pleyer sahifasi ichida bu havolalar 10 daqiqa yashaydi va pleyer ularni o'zi, ko'rinadigan uzilishsiz yangilaydi.

```curl ref=native.embedPage
```

## Iframe parametrlari

Pleyer sahifasi (`embed_url`, Kinescope bilan mos rejimda `{{PLAYER}}/embed/VIDEO_ID`) quyidagi parametrlarni qabul qiladi:

| Parametr | Qiymat | Ma'nosi |
|---|---|---|
| `autoplay` | `1`/`0` | Avtomatik ijro (ovozsiz boshlanishi mumkin) |
| `muted`, `loop`, `playsinline` | `1`/`0` | Ovozsiz, takrorlash, mobilda ichkarida ijro |
| `controls` | `1`/`0` | Boshqaruv panelini ko'rsatish |
| `t` | soniya | Boshlanish nuqtasi |
| `seek`, `duration` | soniya | Faqat bo'lak: `seek` dan boshlab `duration` soniya |
| `quality` | `auto`, `720` | Sifat |
| `texttrack` | `1` yoki til | Subtitrni yoqish (`uz`, `ru`) |
| `audiotrack` | til | Audio til |
| `no_poster` | `1` | Posterni ko'rsatmaslik |
| `title` | `1` | Sarlavhani ko'rsatish |
| `background` | `1` | Fon rejimi: boshqaruvsiz, ovozsiz, takrorlanadi |
| `watermark` | matn | Tokensiz rejimda watermark matni |
| `enableIframeApi` | — | IFrame JS API uchun |

## IFrame JS API

Pleyerni JavaScript orqali boshqarish. Skriptni pleyer hostidan yuklang:

```html
<div id="player"></div>
<script>
  window.onKinescopeIframeAPIReady = function (playerFactory) {
    playerFactory.create("player", {
      url: "{{PLAYER}}/VIDEO_ID",
      size: { width: "100%", height: 480 },
      behavior: { autoPlay: false, muted: true }
    }).then(function (player) {
      player.on(player.Events.Playing, function () { console.log("ijro boshlandi"); });
      player.on(player.Events.TimeUpdate, function (e) { console.log(e.data.currentTime); });
      player.on(player.Events.Ended, function () { console.log("tugadi"); });
      return player.play();
    });
  };
</script>
<script src="{{PLAYER}}/latest/iframe.player.js"></script>
```

Metodlar (hammasi Promise qaytaradi): `play`, `pause`, `stop`, `seekTo(soniya)`, `isPaused`, `isEnded`, `getCurrentTime`, `getDuration`, `getPlaybackRate`, `setPlaybackRate`, `mute`, `unmute`, `isMuted`, `getVolume`, `setVolume(0..1)`, `getVideoQualityList`, `getVideoQuality`, `setVideoQuality`, `enableTextTrack(til)`, `disableTextTrack`, `isFullscreen`, `setFullscreen`, `getPlaylistItem`, `destroy`.

Hodisalar (`player.Events.*`): `Loaded`, `Play`, `Playing`, `Pause`, `Ended`, `TimeUpdate`, `Waiting`, `Progress`, `DurationChange`, `VolumeChange`, `PlaybackRateChange`, `Seeked`, `QualityChanged`, `SizeChanged`, `FullscreenChange`, `Error`, `Destroy`. Mavjud iframe larni avtomatik ulash: skript manziliga `?auto`, iframe manziliga `?enableIframeApi` qo'shing.

## HLS havola

`hls_url` (asosiy API) va `hls_link` (Kinescope bilan mos) — o'z pleyeringiz uchun HLS master playlist. Ular imzolangan va qisqa muddatli; havolalarni himoyalash yoqilganda `hls_url` faqat ilovalarda ijro etiladi (`kind: "app"`, [Havolalarni himoyalash](#uz-link-protection) bo'limiga qarang). Kompaniya sozlamasida "doimiy hls_link" yoqilgan bo'lsa, `hls_link` o'zgarmaydi va har so'rovda yangi imzolangan havolaga yo'naltiradi — bunday havolani bilgan har kim videoni ko'ra oladi.

## Havolalarni himoyalash {#link-protection}

Platforma administratori kompaniyangiz uchun **HLS havolalarini himoyalash**ni yoqqanda, video havolalari faqat bizning pleyerimiz yuklaganda ishlaydi:

| Havola qayerda ishlatiladi | Himoya o'chiq | Himoya yoqilgan |
|---|---|---|
| bizning pleyerda (`embed_url`, Kinescope bilan mos pleyer sahifasi) | ijro etiladi | ijro etiladi |
| brauzer tabida to'g'ridan-to'g'ri ochilganda | ijro etiladi | 403 |
| boshqa saytning pleyeri yoki skriptida | ijro etiladi | 403 |
| o'z domeningizdagi o'z veb-pleyeringizda | ijro etiladi | 403 — o'rniga bizning pleyerni joylang |
| mobil yoki TV ilovangizda, VLC'da (`kind: "app"`) | ijro etiladi | ijro etiladi |

Veb-sahifa bo'lmagan mijozlar uchun — iOS va Android ilovalari (AVPlayer, ExoPlayer), Smart TV, VLC — tokenni `kind: "app"` bilan so'rang:

```curl ref=native.playbackTokenApp
```

- `kind` standart qiymati `web`; javob uni qaytaradi. "app" havolalari faqat API kalitlariga beriladi: tokenni serveringizda so'rang va ilovaga `hls_url` ni uzating — API kalitini hech qachon ilova yoki sahifaga qo'ymang.
- Kinescope bilan mos API havolalari (`hls_link`, doimiy `hls_link`, posterlar) qulflanmaydi.
- Himoya nusxalangan havolalarni tasodifan ulashishni to'xtatadi, qat'iy yuklab oluvchini emas — ekranni yozib olishni hech narsa to'xtatmaydi. Yozuvni tomoshabinga bog'laydigan narsa — harakatlanuvchi watermark.
- Agar biror qurilma himoya yoqilganda ijro eta olmasa, pleyer xabar ko'rsatadi va biz bu xatoni loglarimizda ko'ramiz.

## Domen cheklovlari va watermark

- Pleyer faqat kompaniyaning ruxsat etilgan domenlaridagi sahifalarda ochiladi (`frame-ancestors`). Domenlar admin panelda yoki `POST /v1/privacy-domains` orqali boshqariladi.
- Harakatlanuvchi watermark `viewer_id` ni ko'rsatadi: yozib olingan videoni kim tarqatganini aniqlash mumkin. Kompaniya logotipi videoga ham "kuydiriladi".

## Tokensiz rejim (Kinescope bilan mos)

Platforma administratori kompaniya uchun yoqqanda, `embed_link`/`play_link` token bo'lmasa ham ishlaydi:

| Maxfiylik | To'g'ridan-to'g'ri havola | Ruxsat etilgan domendagi iframe | Boshqa joydagi iframe |
|---|---|---|---|
| `anywhere` | ijro etiladi | ijro etiladi | ijro etiladi |
| domenlar ro'yxati | yo'q | ijro etiladi | yo'q |
| `nowhere` | yo'q | yo'q | yo'q |

> Kelishuvlar: tokensiz ko'rishda tomoshabin ma'lum emas — watermark faqat kompaniya nomini ko'rsatadi, yozib olingan videoni tomoshabinga bog'lab bo'lmaydi. Domen ro'yxati brauzer `Referer` sarlavhasi orqali tekshiriladi, shuning uchun sahifangiz `Referrer-Policy: no-referrer` yubormasligi kerak. Maxfiy darslar uchun tokenli `embed_url` ni afzal ko'ring.
