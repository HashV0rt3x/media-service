# Autentifikatsiya {#auth}

Har bir so'rov `Authorization: Bearer <kalit>` sarlavhasini yuboradi. Kalitlar faqat xesh ko'rinishida saqlanadi va doimiy vaqtda solishtiriladi.

## API kalitlar

- Ko'rinishi: `msk_` + 12 belgili prefiks + maxfiy qism. Admin paneldagi **API kalitlar** sahifasida yaratiladi va bekor qilinadi.
- Kalit butun kompaniya uchun amal qiladi (video yaratish, o'chirish, webhooklar).
- Yuklash uchun `upload.token` beriladi — u faqat bitta video faylini yuklashga ruxsat beradi va 24 soatda tugaydi.

## Kinescope bilan mos tokenlar

- Ko'rinishi: UUID (masalan `e51e55a1-…`). Admin paneldagi **Moslik API tokenlari** bo'limida yaratiladi.
- Ruxsatlar: `read` (GET), `write` (POST, PUT, PATCH), `delete` (DELETE). Masalan, faqat ro'yxat oladigan tizim uchun faqat `read` bering.
- Bu tokenlar faqat Kinescope bilan mos API hostlarida ishlaydi.

## Kalitlarni almashtirish

1. Yangi kalit yarating.
2. Serveringizdagi sozlamani yangilang va ishga tushiring.
3. Eski kalit endi ishlatilmayotganiga ishonch hosil qiling (sahifada "oxirgi ishlatilgan" vaqti ko'rinadi) va uni bekor qiling.

## Kalitni brauzerga hech qachon qo'ymang

> Kalit — butun kompaniyangiz hisobi. Uni JavaScript, mobil ilova yoki HTML ga yozmang. Brauzerga faqat serveringiz olgan qisqa muddatli `embed_url` yoki tokensiz pleyer havolasini bering.

Noto'g'ri kalit bilan ko'p urinishlar IP bo'yicha vaqtincha bloklanadi (`429`).
