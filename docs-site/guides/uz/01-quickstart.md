# Tezkor boshlash {#quickstart}

Videoni yuklash va saytingizda ko'rsatish uchun oltita qadam. Har bir misol to'liq ishlaydi: yuqoridagi "Sinab ko'rish" maydonlariga test qiymatlarini kiriting yoki misoldagi `YOUR_API_KEY` va `media.example.com` ni o'zingiznikiga almashtiring.

## 1. API kalitini oling

Kompaniya administratori admin paneldagi **API kalitlar** sahifasida kalit yaratadi. Kalit faqat bir marta ko'rsatiladi; uni serveringizdagi maxfiy sozlamalarda saqlang.

## 2. Video yarating

```curl ref=native.createVideo
```

Javobdagi `video.id` — video identifikatori, `upload.token` — shu video faylini yuklash uchun bir martalik ruxsat.

## 3. Faylni yuklang (tus)

Yuklashni boshlang, keyin faylni yuboring. Aloqa uzilsa, `HEAD` so'rovi qayerdan davom ettirishni aytadi.

```curl ref=native.tusCreate
```

```curl ref=native.tusPatch
```

## 4. Tayyor bo'lishini kuting

Eng yaxshi yo'l — [webhook](#uz-webhooks): `video.partial_ready` birinchi sifat tayyor bo'lganda, `video.ready` hammasi tayyor bo'lganda keladi. Yoki holatni so'rang (5 soniyadan tez-tez emas):

```curl ref=native.getVideo
```

## 5. Playback token oling

Har bir tomoshabin sahifani ochganda serveringiz qisqa muddatli imzolangan havolalarni oladi. `viewer_id` videodagi harakatlanuvchi watermarkda ko'rinadi.

```curl ref=native.createPlaybackToken
```

## 6. Saytga joylang

`embed_url` ni iframe ga qo'ying:

```html
<iframe src="EMBED_URL" width="960" height="540" allow="autoplay; fullscreen; picture-in-picture; encrypted-media" allowfullscreen></iframe>
```

Pleyer faqat kompaniyangiz uchun ruxsat etilgan domenlarda ochiladi (`frame-ancestors`).
