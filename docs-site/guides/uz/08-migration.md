# Kinescope'dan ko'chish {#migration}

Kinescope bilan ishlaydigan integratsiya o'zgarmaydi: faqat manzillar va token almashadi.

| Kinescope | media-service |
|---|---|
| `https://api.kinescope.io` | `{{COMPAT_API}}` |
| `https://uploader.kinescope.io` | `{{COMPAT_UPLOADER}}` |
| `https://kinescope.io/embed/…`, `https://kinescope.io/…` | `{{PLAYER}}/embed/…`, `{{PLAYER}}/…` |
| `https://player.kinescope.io/latest/iframe.player.js` | `{{PLAYER}}/latest/iframe.player.js` |
| API token | biz bergan UUID token |

Webhooklarni qayta yarating (`POST /v1/webhooks`): payload bir xil, lekin qo'shimcha `X-Signature` sarlavhalari bilan.

```curl ref=compat.listProjects
```

## Farqlar

Qamrovdan tashqaridagi imkoniyatlar (live, Speak, DRM, analitika va boshqalar) `501` va `501501` kodini qaytaradi:

```curl ref=compat.outOfScope
```

Ataylab qilingan farqlar (spetsifikatsiyadan, ingliz tilida):

@@differences@@

## Mavjud videolarni ko'chirish

Biz `mediactl import kinescope` vositasi bilan Kinescope hisobingizdagi loyihalar, papkalar, videolar, subtitrlar va posterlarni ko'chiramiz:

1. Bizga faqat o'qish huquqli Kinescope tokenini bering.
2. Avval sinov rejimi (dry run): hech narsa yozilmaydi, hisobot nima ko'chishini, nima ko'chmasligini va ID to'qnashuvlarini ko'rsatadi.
3. Hisobotni birga ko'rib chiqamiz, keyin haqiqiy ko'chirish (`--apply`). To'xtasa, xuddi shu buyruq davom ettiradi.
4. Loyiha, papka va video ID lari saqlanadi; eski raqamli va base58 havolalar ham ishlaydi. Kinescope API yuklab olish havolasini bermagan videolar hisobotda alohida ro'yxatda bo'ladi.

## Sinov ma'lumotlarini tozalash

Loyiha va papka faqat bo'sh bo'lganda o'chiriladi (aks holda `409`). Avval videolarni o'chiring:

```curl ref=compat.deleteVideo2
```

```curl ref=compat.deleteVideo3
```

```curl ref=compat.deleteVideo4
```
