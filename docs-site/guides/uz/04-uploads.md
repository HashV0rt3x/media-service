# Yuklash {#uploads}

## tus — davom ettiriladigan yuklash

Asosiy API [tus 1.0.0](https://tus.io/protocols/resumable-upload) protokolidan foydalanadi. `POST /v1/videos` javobidagi `upload.url`, `upload.token` va `upload.metadata` ni ishlating.

1. `POST /v1/uploads/` — `Upload-Length` (bayt) va `Upload-Metadata: video_id <base64>` bilan. Javob `Location` sarlavhasida yuklash manzilini beradi.
2. `PATCH <Location>` — faylni yoki uning qismini `Upload-Offset` bilan yuboring.
3. Uzilsa: `HEAD <Location>` joriy `Upload-Offset` ni qaytaradi, o'sha joydan davom eting.

```curl ref=native.tusHead
```

Brauzerdan yuklash uchun [tus-js-client](https://github.com/tus/tus-js-client) mos keladi; `upload.token` ni serveringizdan oling, API kalitni emas.

Katta fayllar: bo'laklab yuboring (`chunkSize: 32 * 1024 * 1024`) va mijoz o'sib boruvchi kutish bilan qayta urinsin (`retryDelays: [0, 1000, 2000, 4000, 8000, 16000, 30000, 30000]`). Bitta yuklash uchun bir vaqtda faqat bitta PATCH. Uzilib qolgan bo'lak serverdagi offsetdan davom ettiriladi; server allaqachon olgan baytlarni takrorlagan PATCH `409` bilan rad etilmaydi, saqlangan offsetdan qabul qilinadi.

## Bitta so'rovda yuklash (Kinescope bilan mos)

```curl ref=compat.uploadVideo
```

Kichik fayllar uchun qulay. Katta fayllar uchun `/v2/init` + tus ishlating:

```curl ref=compat.uploadInit
```

```curl ref=compat.uploadTusHead
```

```curl ref=compat.uploadTusPatch
```

`filesize` berilmasa, qaytgan manzilga faylni bitta `POST` bilan yuborish mumkin:

```curl ref=compat.initPlain
```

```curl ref=compat.uploadSendFile
```

## URL orqali yuklash

```curl ref=compat.uploadByURL
```

Faqat to'g'ridan-to'g'ri fayl havolalari (http/https, ochiq internet manzili). YouTube va boshqa sahifa havolalari qabul qilinmaydi (`501`). Yuklab olish fonda bo'ladi; holat `pending`, keyin odatdagi bosqichlar.

## Papka yuklash va nomlash qoidalari

Admin panelda butun papkani yuklash mumkin. Ichki papkalar saqlanadi, video sarlavhasi — fayl nomi. Bir xil nomli qo'shimcha fayllar avtomatik biriktiriladi:

| Fayl | Nima bo'ladi |
|---|---|
| `lesson1.mp4` | video |
| `lesson1.uz.srt`, `lesson1.ru.vtt` | shu videoning subtitrlari (til — nomdagi kod) |
| `lesson1.ru.m4a` | qo'shimcha audio til |
| boshqa fayllar | "O'tkazib yuborildi" ro'yxatida, sababi bilan |

Til kodlari: ISO 639-1 (`uz`, `ru`, `en`, `kk`, `tg`, `ky`, `tr` va boshqalar).

## Cheklovlar

- Fayl hajmi, davomiyligi va umumiy hajm kompaniya bo'yicha belgilanadi (odatda 5 GiB, 4 soat). Oshib ketsa `413` yoki `403 quota_exceeded`.
- Har bir fayl `ffprobe` bilan tekshiriladi; video bo'lmasa — `video.failed` va `failure_reason`.
- Qabul qilinadigan formatlar: MP4, MOV, MKV, WebM va boshqa keng tarqalgan formatlar (H.264, H.265, VP9, AV1 va h.k.).
