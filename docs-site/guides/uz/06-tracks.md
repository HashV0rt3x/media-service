# Audio tillar va subtitrlar {#tracks}

Bitta video bir nechta audio tilda va subtitrlar bilan ko'rsatiladi. Til qo'shish yoki o'zgartirish videoni qayta kodlamaydi.

## Subtitrlar

```curl ref=native.addSubtitle
```

- Formatlar: SRT va WebVTT, hajmi 2 MiB gacha.
- Kodirovkalar avtomatik aniqlanadi: UTF-8, UTF-8 BOM, UTF-16, Windows-1251 (ruscha). O'zbekcha belgilar (oʻ, gʻ, ʼ) saqlanadi.
- Xavfsizlik: matnda faqat `b`, `i`, `u` teglari qoladi; tahlil qilib bo'lmaydigan fayl qator raqami bilan rad etiladi.
- O'zgartirish: til, nom, vaqt siljishi (`offset_ms`), standart, "forced".

```curl ref=native.updateSubtitle
```

```curl ref=native.listTracks
```

## Qo'shimcha audio til

Audio faylni (yoki ovozi olinadigan video faylni) tus bilan yuklang. Davomiyligi video bilan ±1 soniya mos kelishi kerak.

```curl ref=native.createAudioTrack
```

```curl ref=audio.tusCreate
```

```curl ref=audio.tusPatch
```

```curl ref=native.updateAudioTrack
```

## Kinescope bilan mos API

Subtitrlar `POST /v1/videos/{video_id}/subtitles` (multipart: `language`, `description`, `file`) orqali qo'shiladi; tartibi `PATCH …/subtitles/reorder` bilan o'zgaradi.

```curl ref=compat.addSubtitle
```

```curl ref=compat.reorderSubtitles
```
