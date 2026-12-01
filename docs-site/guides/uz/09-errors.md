# Xatolar, cheklovlar, sahifalash {#errors}

## Asosiy API xatolari

```json
{"error": {"code": "not_found", "message": "video not found", "request_id": "…"}}
```

| Status | `code` | Ma'nosi |
|---|---|---|
| 400 | `invalid_argument`, `invalid_body`, `invalid_subtitle`, `invalid_url`, `invalid_event` | noto'g'ri so'rov |
| 401 | `unauthorized` | kalit yo'q yoki noto'g'ri |
| 403 | `quota_exceeded` | kompaniya hajmi tugagan |
| 404 | `not_found` | topilmadi (yoki boshqa kompaniyaniki) |
| 409 | `invalid_state`, `not_ready`, `upload_started`, `legacy_audio`, `limit_reached` | hozirgi holatda mumkin emas |
| 413 | `too_large` | fayl juda katta |
| 429 | `rate_limited` | juda ko'p so'rov (`Retry-After` ni kuting) |
| 500 | `internal` | ichki xato (`request_id` ni yuboring) |

## Kinescope bilan mos xatolar

```json
{"error": {"code": 400404, "message": "not found"}}
```

Asosiy kodlar: `100101` (sarlavha yo'q), `100102` (token noto'g'ri), `100103` (ruxsat yo'q), `400400` (tekshiruv xatosi, `invalid_params` bilan), `400404` (topilmadi), `400216` (saralash maydoni noto'g'ri), `409322` (video almashtirilmoqda), `501501` (qamrovdan tashqari).

## So'rovlar cheklovi

Standart qiymatlar (kompaniyangiz uchun boshqacha bo'lishi mumkin): API kalit bo'yicha soniyasiga 20 ta so'rov (40 tagacha portlash), playback token uchun soniyasiga 50 ta. Oshib ketsa `429` va `Retry-After` sarlavhasi.

## Sahifalash va saralash

- Asosiy API: `GET /v1/videos?limit=25` → javobda `next_cursor`; keyingi sahifa: `?cursor=<next_cursor>`.
- Kinescope bilan mos: `page` (1 dan), `per_page` (100 gacha); javobda `meta.pagination.total`. Ruxsat etilgan domenlar `offset`/`limit` bilan.
- Saralash: `order=created_at.desc,title.asc` (yo'nalish kichik harflarda).

## Video holatlari

@@lifecycle@@

`partial: true` — video allaqachon ijro etiladi, yuqori sifatlar qo'shilmoqda.

## Ko'p beriladigan savollar

**Video qancha vaqtda tayyor bo'ladi?** Birinchi sifat odatda video davomiyligining bir qismida tayyor bo'ladi; `video.partial_ready` ni kuting.

**Tomoshabin videoni yuklab olishi mumkinmi?** Havolalar imzolangan va qisqa muddatli, video bo'laklarga bo'lingan; ekrandan yozib olishning oldini olib bo'lmaydi, lekin watermark tarqatuvchini ko'rsatadi.

**API kalit qanday o'g'irlanmaydi?** Uni faqat serveringizda saqlang, brauzerga bermang, vaqti-vaqti bilan almashtiring.

**Kinescope SDK lari ishlaydimi?** IFrame API va iframe havolalari ishlaydi. Kinescope npm paketlari o'z skript manzilini ishlatadi; ularni biznikiga yo'naltirib bo'lmasa, IFrame API dan to'g'ridan-to'g'ri foydalaning.

## O'zgarishlar tarixi

- **2026-12-02** — 1.0: asosiy API ma'lumotnomasi, Kinescope bilan mos API (VOD), tokensiz pleyer rejimi, ushbu sahifa.
