# media-service — Texnik yo'l xaritasi

Vimeo'ga o'xshash, Go'da yozilgan, o'z serverimizda turadigan video servis.
Birinchi mijoz (pilot): **MyRobo**. Pilotdan muvaffaqiyatli o'tgach, bozorga chiqamiz.

Har bir bosqich tuzilishi: **Maqsad → Vazifalar → Tayyor mezoni → Prompt**.
Qoida: oldingi bosqichning "Tayyor mezoni" bajarilmaguncha keyingisiga o'tilmaydi.

---

## 0-bosqich. Tayyorgarlik

**Maqsad:** ish muhiti va repozitoriy tayyor.

**Vazifalar:**
- GitHub'da `media-service` repozitoriysini oching.
- `docs/ARCHITECTURE.md` va `docs/ROADMAP.md` (shu fayl) ni repozitoriyga qo'ying.
- Kompyuterda: Go (eng so'nggi barqaror versiya), Docker, FFmpeg, `sqlc`, `goose`, `golangci-lint`.
- `testdata/` uchun 3–4 ta kichik namunaviy video tayyorlang: qisqa 720p, 1080p, vertikal (telefon), buzilgan fayl.

**Tayyor mezoni:** `go version`, `ffmpeg -version`, `docker compose version` ishlaydi; repo GitHub'da.

---

## 1-bosqich. Loyiha skeleti

**Maqsad:** ishga tushadigan, lekin hali video bilan ishlamaydigan api va worker.

**Vazifalar:**
- Papka tuzilishi (`docs/ARCHITECTURE.md`dagi kabi), `go.mod`.
- `internal/config` — muhit o'zgaruvchilaridan konfiguratsiya.
- `log/slog` bilan JSON log, request ID middleware.
- `/healthz` va `/readyz` (Postgres'ga ulanishni tekshiradi), `/metrics`.
- `deploy/docker-compose.yml`: Postgres, api, worker, nginx.
- `Makefile`: `run`, `test`, `lint`, `migrate`, `sqlc`.
- GitHub Actions: test + lint + multi-arch (amd64/arm64) image build.

**Tayyor mezoni:** `docker compose up` bilan hammasi ko'tariladi, `/readyz` 200 qaytaradi, CI yashil.

**Prompt:**
> Read docs/ARCHITECTURE.md and docs/ROADMAP.md. Implement Phase 1 (project skeleton). First show me a plan with the files you will create, then wait for my approval.

---

## 2-bosqich. Ma'lumotlar bazasi va Storage

**Maqsad:** asosiy jadvallar va fayl saqlash qatlami.

**Vazifalar:**
- goose migratsiyalari: `tenants`, `api_keys`, `videos`, `renditions`, `webhook_endpoints`, `webhook_deliveries`.
- `videos.status` holatlari: `created → uploading → uploaded → processing → ready | failed`.
- sqlc so'rovlari.
- `internal/storage.Storage` interfeysi: `Put`, `Open`, `Delete`, `Exists`, `PathFor` (faqat localfs uchun).
- `localfs` implementatsiyasi + testlar.
- `internal/video` servisi: holat o'tishlari faqat shu yerda, noto'g'ri o'tish xato qaytaradi.

**Tayyor mezoni:** migratsiyalar oldinga/orqaga ishlaydi; storage va holat mashinasi testlari o'tadi.

**Prompt:**
> Implement Phase 2 from docs/ROADMAP.md. Include table-driven tests for every allowed and forbidden video state transition. Plan first.

---

## 3-bosqich. Tenant, API kalitlar, yuklash

**Maqsad:** mijoz API kaliti bilan video yarata oladi va katta faylni to'xtab-davom etib yuklay oladi.

**Vazifalar:**
- API kalitlar: yaratishda bir marta ko'rsatiladi, bazada hash holida saqlanadi.
- Auth middleware (`Authorization: Bearer <api_key>`).
- `POST /v1/videos` → video yozuvi + yuklash havolasi.
- tusd v2 ni kutubxona sifatida ulash (`/v1/uploads/`), yuklash tugaganda holat `uploaded` bo'ladi va transkodlash ishi navbatga qo'yiladi.
- Cheklovlar: maksimal hajm, tenant bo'yicha kvota.
- `GET /v1/videos/{id}`, `GET /v1/videos`, `DELETE /v1/videos/{id}`.

**Tayyor mezoni:** 1 GB fayl yuklanadi, o'rtada uzilib qayta davom ettiriladi; noto'g'ri kalit bilan 401.

**Prompt:**
> Implement Phase 3. Use tusd v2 as a Go library, not as a separate binary. Store API keys hashed and compare in constant time. Plan first.

---

## 4-bosqich. Transkodlash worker

**Maqsad:** yuklangan video HLS formatiga aylanadi.

**Vazifalar:**
- Postgres asosidagi navbat (River) `internal/queue` interfeysi orqasida.
- `ffprobe` bilan tekshirish: haqiqiy video ekanligi, davomiyligi, o'lchami. Buzilgan fayl → `failed` va sababi yoziladi.
- FFmpeg: H.264 + AAC, HLS fMP4 (CMAF), 4 soniyali segmentlar.
- Sifatlar: 360p, 720p, 1080p (manbadan katta qilinmaydi).
- **Tez nashr:** avval 360p tayyorlanadi, video ko'rishga ochiladi (`partial=true`), qolganlari keyin master playlist'ga qo'shiladi.
- Poster (thumbnail) rasmi.
- Qayta urinish (retry) va timeout; worker to'xtasa ish yo'qolmaydi.
- `exec.Command` faqat argumentlar ro'yxati bilan, shell orqali emas.

**Tayyor mezoni:** `testdata/`dagi barcha videolar to'g'ri ishlanadi, buzilgani `failed` bo'ladi; worker o'ldirilsa ish qayta bajariladi.

**Prompt:**
> Implement Phase 4. Wrap ffmpeg/ffprobe in internal/transcode with argument slices only, never shell strings. Implement fast publish (360p first). Add integration tests using files in testdata/. Plan first.

---

## 5-bosqich. Tarqatish va pleyer

**Maqsad:** video xavfsiz va tez ko'rsatiladi.

**Vazifalar:**
- nginx HLS fayllarni diskdan to'g'ridan-to'g'ri beradi, `secure_link` bilan imzoni tekshiradi.
- Token URL **yo'lida** bo'ladi (`/hls/{token}/{expires}/{video_id}/...`), shunda playlist'dagi nisbiy segment havolalari tokenni o'zi meros oladi.
- `POST /v1/videos/{id}/playback-token` — qisqa muddatli (masalan, bir necha soat) token.
- `/embed/{video_id}?token=...` — hls.js asosidagi pleyer sahifasi.
- Domen cheklovi: `Content-Security-Policy: frame-ancestors <tenant domenlari>`.
- Pleyerda dinamik watermark (ko'ruvchi ID si), vaqti-vaqti bilan joyi o'zgaradi.
- To'g'ri kesh sarlavhalari: segmentlar uzoq keshlanadi, playlist qisqa.

**Tayyor mezoni:** muddati o'tgan yoki o'zgartirilgan token bilan 403; ruxsat etilmagan saytda embed ochilmaydi; telefon va kompyuter brauzerlarida ishlaydi.

**Prompt:**
> Implement Phase 5. Write the nginx config with secure_link where the token is part of the path so relative segment URLs in playlists keep working. Build the embed page with hls.js and a moving viewer-ID watermark. Plan first.

---

## 6-bosqich. Webhook'lar

**Maqsad:** mijoz (MyRobo) video holati haqida avtomatik xabar oladi.

**Vazifalar:**
- Hodisalar: `video.ready`, `video.partial_ready`, `video.failed`, `video.deleted`.
- HMAC-SHA256 imzo (`X-Signature` sarlavhasi), tenant uchun alohida maxfiy kalit.
- Qayta yuborish: eksponensial kechikish bilan, yuborishlar tarixi bazada.

**Tayyor mezoni:** test qabul qiluvchi server imzoni tekshira oladi; u o'chiq bo'lsa ham xabar keyinroq yetib boradi.

**Prompt:**
> Implement Phase 6: HMAC-signed outgoing webhooks with retries and delivery history. Add an example verification snippet in docs/. Plan first.

---

## 7-bosqich. MyRobo integratsiyasi

**Maqsad:** MyRobo darslari videolari shu servis orqali ishlaydi.

**Vazifalar (MyRobo tomonida):**
- MyRobo uchun tenant va API kalit yaratish, domenini ruxsat ro'yxatiga qo'shish.
- O'qituvchi dars yaratganda: API orqali video yaratish va yuklash.
- Webhook qabul qilish: video tayyor bo'lganda dars ochiladi.
- O'quvchi darsni ochganda: shu o'quvchi uchun playback token olish va embed qilish.
- Mavjud videolarni ko'chirish skripti.

**Tayyor mezoni:** kamida bitta kurs to'liq yangi servisda ishlaydi.

---

## 8-bosqich. Kuzatuv va pilot o'lchovlari

**Maqsad:** "ishlayapti" degan gap raqamlarga asoslanadi.

**Vazifalar:**
- Worker metrikalari: transkodlash vaqti, xatolar, navbat uzunligi.
- Pleyerdan QoE ma'lumotlari: boshlanish vaqti, buferlanish ulushi, pleyer xatolari.
- Grafana dashboard + Loki loglari + Alertmanager ogohlantirishlari.
- Xarajat hisobi: 1 soat video uchun disk va trafik.

**Tayyor mezoni:** dashboard'da barcha pilot ko'rsatkichlari real vaqtda ko'rinadi.

**Prompt:**
> Implement Phase 8: Prometheus metrics for the worker and an endpoint that collects player QoE beacons (startup time, rebuffering ratio, errors). Provide a Grafana dashboard JSON in deploy/. Plan first.

---

## 9-bosqich. Mustahkamlash

**Maqsad:** servis haqiqiy yukka va hujumlarga tayyor.

**Vazifalar:**
- Rate limiting (API va token so'rovlari).
- Zaxira: Postgres (avtomatik backup) va media disk, qayta tiklashni amalda sinash.
- Yuklama testi (k6): bir vaqtda ko'p ko'ruvchi va bir nechta yuklash.
- Xavfsizlik tekshiruvi: Trivy bilan image skan, `govulncheck`, token va auth testlari.
- Docker Swarm `stack.yml` (MyRobo infratuzilmasi uchun), resurs cheklovlari.

**Tayyor mezoni:** backup'dan tiklash ishlaydi; yuklama testida xatolar chegarasidan oshmaydi; kritik zaifliklar yo'q.

---

## 10-bosqich. Admin panel (ichki boshqaruv)

**Maqsad:** pilotni boshqarish uchun ichki admin paneli (mijozlar uchun ommaviy dashboard emas).

**Vazifalar:**
- `cmd/api` ichida `/admin` ostida server tomonida render qilinadigan Go `html/template` + htmx. Alohida frontend loyiha va Node build yo'q; statik fayllar `go:embed` bilan, htmx lokal (CDN yo'q).
- Oddiy, toza, mobil qurilmada ishlaydigan dizayn; matnlar o'zbekcha (asosiy) va inglizcha.
- Xavfsizlik: alohida admin akkauntlari (argon2id parol, ixtiyoriy TOTP 2FA), sessiya cookie (HttpOnly, Secure, SameSite=Strict, qisqa kutish muddati), har bir o'zgartiruvchi so'rovda CSRF token, login urinishlarini cheklash va bloklash, audit jurnali (kim, nima, qachon, IP), qat'iy CSP (inline skriptlarsiz), `mediactl admin create`.
- Sahifalar: umumiy ko'rinish; tenantlar (domenlar, logotip, kvotalar); API kalitlar; videolar (filtr, qidiruv, tafsilotlar, pleyer, qayta transkodlash, o'chirish); yuklash (drag-and-drop, tus, davom ettirish); webhook'lar (yuborishlar tarixi, qayta yuborish); audit jurnali.
- Testlar: auth, 2FA, CSRF, sessiya muddati, bloklash, har bir admin yo'lida avtorizatsiya; Playwright e2e (login, yuklash, video tafsilotlari).

**Tayyor mezoni:** har bir sahifa dev stack'da boshidan oxirigacha ishlaydi, barcha xavfsizlik testlari o'tadi, har bir sahifaning skrinshoti `docs/admin-screenshots/` da.

---

## 11-bosqich. Pilot va bozorga chiqish qarori

**Maqsad:** ma'lumotga asoslangan "chiqamiz / chiqmaymiz" qarori.

**Pilotdan oldin mezonlarni yozib qo'ying (misol, o'zingiz to'g'rilang):**
- 1 oy davomida yuklash/transkodlash xatolari < 1%
- O'rtacha boshlanish vaqti < 2 soniya
- Buferlanish ulushi < 1%
- Hech qanday ma'lumot yo'qolishi yoki xavfsizlik hodisasi yo'q

**Bozorga chiqishdan keyingi bosqichlar (keyinroq):** tariflar va mahalliy to'lov (Payme, Click, Uzum), web dashboard, avtomatik o'zbekcha subtitr, SeaweedFS'ga o'tish, DRM, TAS-IX'dagi edge serverlar.

---

## 12-bosqich. Admin v2: zamonaviy dizayn, ko'p foydalanuvchi va rollar, papka yuklash

**Maqsad:** admin panel bir nechta kompaniya va xodimlar uchun xavfsiz ishlaydi, zamonaviy ko'rinishga ega va butun papkalarni yuklay oladi.

**Vazifalar:**
- Dizayn: chap sidebar (ikonka + nom, yig'iladigan; mobilda hamburger tugmali drawer), dizayn tokenlari (CSS o'zgaruvchilari), yorug' va qorong'i mavzu (foydalanuvchi bo'yicha eslab qolinadi), silliq o'tishlar (`prefers-reduced-motion` hurmat qilinadi). Microsoft Fluent Emoji 3D ikonkalari (MIT) — faqat ishlatilganlari, WebP 48 va 96 px, litsenziya bilan; kichik tugmalar uchun bitta chiziqli SVG ikonka to'plami (MIT/ISC). Server tomonida render + htmx, qat'iy CSP, o'zbekcha va inglizcha, kontrast, fokus holatlari, `aria-label`lar.
- Dizaynni tasdiqlash bosqichi: avval faqat Umumiy ko'rinish, Videolar va Yuklash sahifalari; skrinshotlar `docs/admin-screenshots/v2-preview/` da, egasining tasdig'idan keyin qolgan sahifalar.
- Rollar: `platform_admin` (hamma narsa), `tenant_admin` (o'z kompaniyasi: foydalanuvchilar, kalitlar, domenlar, logotip, webhook'lar, videolar, papkalar), `tenant_editor` (videolar va papkalar), `tenant_viewer` (faqat ko'rish). Har bir foydalanuvchi bitta tenantga tegishli (platform_admin dan tashqari); ruxsatlar har bir yo'l va har bir so'rovda serverda tekshiriladi; tenant_id faqat sessiyadan olinadi.
- Foydalanuvchilarni boshqarish: ro'yxat, yaratish (48 soatlik bir martalik taklif havolasi, foydalanuvchi parolni o'zi qo'yadi va 2FA ni yoqadi), rolni o'zgartirish, o'chirish/yoqish, 2FA ni tiklash. Oxirgi platform_admin yoki tenant_admin ni o'chirib/pasaytirib bo'lmaydi; o'z rolini o'zgartirib bo'lmaydi; audit jurnalida tenant ham yoziladi.
- Papka yuklash: bitta fayl, ko'p fayl va butun papka (ichki papkalar bilan); `folders` jadvali (tenant bo'yicha, ichma-ich); papkalarni ko'rish, yaratish, nomini o'zgartirish, ko'chirish, o'chirish; faqat video fayllar navbatga qo'yiladi, qolganlari "O'tkazib yuborildi" ro'yxatida; navbat: har bir fayl va umumiy progress, bir vaqtda 3 ta tus yuklash, to'xtatish/davom ettirish, xatolarni qayta urinish, sahifa yangilansa ham davom etadi; bir xil nomli video bo'lsa: o'tkazib yuborish / almashtirish / ikkalasini saqlash.
- Testlar: har bir admin yo'li × har bir rol × boshqa tenant foydalanuvchisi matritsasi (boshqa tenantga kirish har doim 403/404), URL va formalardagi har bir ID uchun IDOR testlari, taklif havolasi (bir martalik, muddati o'tadi, o'chirilgan foydalanuvchi uchun ishlamaydi); Playwright: papka yuklash Chrome, Firefox va WebKit'da.

**Tayyor mezoni:** yangi dizayn egasi tomonidan tasdiqlangan va barcha sahifalarga qo'llangan; sidebar desktop va mobilda ishlaydi, ikkala mavzu to'g'ri; rol matritsasi, tenantlararo, IDOR va taklif testlari, lint, govulncheck va Trivy (HIGH/CRITICAL yo'q) o'tadi; kamida 20 ta video va video bo'lmagan fayllar aralash ichma-ich papka Chrome, Firefox va WebKit'da yuklanadi (tuzilma saqlanadi, sarlavha = fayl nomi, boshqa fayllar o'tkazib yuboriladi, uzilgan yuklash sahifa yangilangandan keyin davom etadi); barcha sahifalarning yangi skrinshotlari (desktop + mobil, yorug' + qorong'i); qarorlar yangi ADR da, dalillar `docs/PROGRESS.md` da.

---

## 13-bosqich. Ko'p tilli audio va subtitrlar

**Maqsad:** bitta video bir nechta audio tilda va subtitrlar bilan ko'rsatiladi; tillarni qo'shish yoki o'zgartirish videoni qayta transkodlamaydi.

**Vazifalar:**
- Ko'p audio: manba faylda bir nechta audio oqim bo'lsa, hammasi saqlanadi — har biri bir marta AAC ga kodlanadi va HLS muqobil audio sifatida e'lon qilinadi (`EXT-X-MEDIA TYPE=AUDIO`, barcha video sifatlari uchun bitta `GROUP-ID`); video har bir til uchun emas, bir marta kodlanadi. Har bir oqimning tili `ffprobe` bilan aniqlanadi; teg bo'lmasa foydalanuvchi tilni o'zi belgilaydi.
- Keyinroq qo'shimcha audio til qo'shish: alohida audio fayl (yoki audiosi olinadigan video fayl) yuklanadi; davomiyligi video bilan ±1 soniya mos kelmasa, tushunarli xato bilan rad etiladi. Har bir video uchun standart audio til, tahrirlanadi.
- Subtitrlar: har bir til uchun SRT va WebVTT (video sahifasida va API orqali yuklash); manba fayl ichidagi matnli subtitrlar (subrip/mov_text/webvtt) ham olinadi, rasmli subtitrlar (PGS/VobSub) aniq izoh bilan e'tiborga olinmaydi. SRT serverda WebVTT ga aylantiriladi; kodirovka aniqlanadi (UTF-8, UTF-8 BOM, Windows-1251, UTF-16) va UTF-8 ga o'tkaziladi, o'zbekcha belgilar (oʻ, gʻ, ʼ) saqlanadi.
- Xavfsizlik: cue matnida faqat oddiy formatlash teglari (b, i, u) qoladi, qolgani olib tashlanadi; tahlil qilib bo'lmaydigan fayllar xato qator raqami bilan rad etiladi.
- Subtitrlar HLS master playlistda (`EXT-X-MEDIA TYPE=SUBTITLES`, segmentlangan WebVTT) — hls.js va Safari/iOS native fullscreen'da ishlaydi. Amallar: almashtirish, o'chirish, til nomini o'zgartirish, vaqt siljishi (+/- ms, serverda qo'llanadi), standart qilish, "forced" deb belgilash.
- Subtitr yoki audio qo'shish/o'zgartirish videoni qayta transkodlamaydi: faqat master playlist va o'zgargan treklar qayta yaratiladi.
- Papka yuklashda avtomatik moslash: `dars1.mp4` + `dars1.uz.srt` + `dars1.ru.srt` (+ qo'shimcha audio uchun `dars1.ru.m4a`); til kodi qo'shimchadan (ISO 639-1; uz/ru/en/kk/tg/ky/tr ham). Mosliklar yuklash boshlanishidan oldin navbatda ko'rsatiladi; mos kelmagan fayllar sababi bilan "O'tkazib yuborildi" ro'yxatida.
- Pleyer: audio va subtitr menyulari (klaviatura bilan boshqariladi), til nomlari o'z tilida (Oʻzbekcha, Русский, English). Standart tanlov: videoning standarti yoki tomoshabin brauzerining tili; tanlov `localStorage` da eslab qolinadi (try/catch ichida). Subtitrlar watermark ustida va iOS'dagi maxsus fullscreen'da o'qiladigan bo'lib qoladi.
- Admin, API, webhook'lar: video sahifasida "Til va subtitrlar" bo'limi (yuqoridagi amallar bilan, tasdiqlangan dizaynda); audio treklar va subtitrlarni ko'rish/qo'shish/o'chirish uchun API; `video.tracks_updated` webhook hodisasi. Rollar va tenant izolyatsiyasi boshqa joylardagidek (viewer faqat ko'radi, boshqa tenant ID si → 404); yangi yo'llar rol matritsasi va IDOR testlariga qo'shiladi.

**Tayyor mezoni:** 2 ta audio tilli manba Chrome, Firefox va WebKit'da audio almashtirish bilan ijro etiladi; UTF-8 va Windows-1251 (ruscha) SRT fayllari hamda oʻ/gʻ li o'zbekcha fayl to'g'ri ko'rinadi; `<script>` li zararli SRT tozalanadi (test); papka yuklash uz/ru subtitrlarni avtomatik biriktiradi; subtitr qo'shish qayta transkodlamaydi (test transcode job yaratilmaganini tekshiradi); subtitrlar iOS (WebKit) fullscreen emulyatsiyasida ko'rinadi; skrinshotlar yangilangan; ADR yozilgan.

---

## 14-bosqich. Kinescope bilan mos API (VOD yadrosi) va import

**Maqsad:** Kinescope'ga ulangan mijoz bizga faqat bazaviy URL'larni (API, uploader, pleyer/embed hostlari) va API tokenni almashtirib o'tadi. Import qilingandan keyin mavjud Kinescope video/loyiha/papka ID lari ishlashda davom etadi.

**Vazifalar:**
- Avval shartnoma: Kinescope'ning ochiq hujjatlari (docs.kinescope.com: API reference, General API guidelines, File upload via API, Tus misoli, Webhook types, pleyer: oddiy iframe embed, IFrame API, web components) o'qiladi, xotiraga tayanilmaydi. `docs/kinescope-compat/contract.md`: har bir endpoint uchun method, path, host, auth, so'rov parametrlari/headerlari/body, javob maydonlari va turlari, status enum, xato kodlari — har biri manba URL bilan; hujjatda yo'q narsa "unknown — verify with a real account" deb belgilanadi. Shartnomadan `kinescope-compat.yaml` (OpenAPI) va contract testlar; quyidagi hamma narsa faqat shu shartnomaga qarab yoziladi.
- Qamrov (faqat VOD yadrosi): loyihalar, papkalar, videolar (ro'yxat `page`/`per_page`/`order` bilan, olish, yangilash, ko'chirish, o'chirish); upload v2 (`/v2/init`, bitta so'rovli `/v2/video` — `X-Parent-ID`, `X-Video-Title`, `X-Video-Description`, `X-File-Name`, `X-Video-URL`, `X-Replace-Video-ID` headerlari, qaytarilgan endpoint'da tus); subtitrlar (qo'shish/ro'yxat/yangilash/o'chirish); posterlar (yuklash/ro'yxat/faol qilish/o'chirish); privacy domenlar; webhook'lar (yaratish/ro'yxat/yangilash/o'chirish) — `media.update.status` Kinescope payload formatida; video obyekti maydonlari (status enum, duration, play_link, embed_link, hls_link, subtitles, qo'llab-quvvatlaganimizcha assets).
- Qamrovdan tashqari (Kinescope uslubidagi 404/501 xato, tushunarli xabar bilan): live/events, Speak, DRM, analitika, billing, CDN zonalar, unique codes, annotatsiyalar, playlistlar, cut/concat.
- Moslik qatlami: alohida handlerlar `internal/kinescopecompat` da, alohida hostlarda (`COMPAT_API_HOST`, `COMPAT_UPLOADER_HOST`, `COMPAT_PLAYER_HOST` sozlanadi); mavjud servislarimizga tarjima qiladi, biznes mantiq takrorlanmaydi. Javob konvertlari shartnomadagidek: `{data}`, `{meta:{pagination,order}, data}`, `{error:{code,message,detail,invalid_params}}`. UUID ko'rinishidagi API tokenlar tenant API kalitlariga bog'lanadi (boshqa kalitlar kabi faqat hash saqlanadi). Bizning lifecycle va Kinescope status enum o'rtasidagi moslik hujjatlashtiriladi va testlanadi.
- Xavfsizligimiz o'chmaydi: tenant izolyatsiyasi, rollar, imzolangan HLS, domen cheklovlari, watermark, rate limitlar. Webhook'larga qo'shimcha HMAC header qo'shiladi, lekin payload formati o'zgarmaydi.
- Embed va pleyer: pleyer hostida `/embed/<id>` va `/<id>` sahifalari, shartnomadagi query parametrlari bilan (seek, duration, autoplay, preload, no_poster va h.k.). Bir xil ommaviy interfeysli JavaScript IFrame API (`onKinescopeIframeAPIReady(playerFactory)`, create opsiyalari, shartnomadagi asosiy metodlar va hodisalar) — noldan yoziladi.
- Muhim: Kinescope kodi, CSS, assetlari, logotiplari yoki matnlari ko'chirilmaydi; faqat hujjatlashtirilgan interfeys amalga oshiriladi. Mahsulot UI'sida Kinescope nomi ishlatilmaydi; "Kinescope-compatible API" faqat hujjatlarda.
- Import (`mediactl import kinescope`): mijozning Kinescope API tokeni bilan (faqat o'qish) loyihalar, papkalar, videolar, subtitrlar va posterlar eksport qilinadi, manba yoki eng yaxshi mavjud asset yuklab olinadi va asl ID lar saqlangan holda import qilinadi (UUID lar va raqamli embed ID lar alias sifatida). Davom ettiriladigan, idempotent, standart holatda `--dry-run`, rate limitli, progress va yakuniy hisobot (import qilindi / o'tkazib yuborildi / xato — sabablari bilan). ID to'qnashuvi aniqlansa to'xtaydi. Manba fayli API orqali yuklab olinmaydigan videolar hisobotda alohida ro'yxatda.

**Tayyor mezoni:** `contract.md` manba URL'lari bilan; qamrovdagi har bir endpoint uchun contract testlar o'tadi; faqat Kinescope hujjatlariga qarab yozilgan namuna mijoz (curl skriptlar + kichik Go mijoz) faqat bazaviy URL va token almashtirilib bizning compat hostlarda ishlaydi; embed va IFrame API demo sahifasi Chrome, Firefox va WebKit'da ishlaydi; import soxta (mock) Kinescope serveriga qarshi testlangan (haqiqiy akkaunt bilan — keyinroq, egasining vazifasi); rol/tenant/IDOR testlari compat yo'llarga kengaytirilgan; ADR yozilgan.

---

## 15-bosqich. Mijozlar uchun hujjat sahifasi

**Maqsad:** mijoz dasturchilari uchun bitta, mustaqil, oflayn ishlaydigan HTML hujjat sahifasi (o'zbekcha, inglizcha almashtirish bilan), spetsifikatsiyalardan avtomatik yaratiladi va API hostlarida `/docs` manzilida ham ochiladi.

**Vazifalar:**
- Asosiy API uchun `docs/api/openapi.yaml` (barcha ommaviy endpointlar) va uning contract testlari (Kinescope-mos API'dagi kabi harness bilan).
- Generator (`go run ./tools/gendocs`, `make docs-html`): `openapi.yaml`, `kinescope-compat.yaml` va bir nechta Markdown bo'limlaridan `docs-site/integration.html` ni yaratadi; CI commit qilingan fayl generator natijasidan farq qilsa yiqiladi. Markdown faqat hujjatlashtirilgan kichik to'plam, hammasi sukut bo'yicha escape qilinadi, faqat http/https/mailto/#anchor havolalar.
- Mazmun: tezkor boshlash (har qadam uchun bitta curl), autentifikatsiya, barcha endpointlar uchun to'liq ma'lumotnoma (curl misollari bilan), yuklash (tus, bitta so'rov, URL, papka nomlash qoidalari), ijro (playback token, iframe parametrlari, IFrame JS API, HLS havola, domen cheklovlari, watermark, tokensiz rejim), audio va subtitrlar, webhook'lar (HMAC tekshirish misollari: curl/openssl, Go, Python, Node, PHP; Basic auth), Kinescope'dan ko'chish (farqlar jadvali, import), xatolar, rate limitlar, sahifalash, saralash, holatlar diagrammasi, FAQ, o'zgarishlar tarixi.
- UI: tasdiqlangan B palitrasi, qidiruvli chap navigatsiya, yorug'/qorong'i mavzu, har bir kod blokida nusxa olish tugmasi, sahifa yuqorisida "Sinab ko'rish" o'zgaruvchilari (BASE_URL, API_KEY, VIDEO_ID — faqat brauzerda, sessionStorage, hech qayerga yuborilmaydi, DEV-ONLY ogohlantirish), har bir endpoint uchun anchor, moslashuvchan va qulay (accessibility).
- `/docs` asosiy va Kinescope-mos API hostlarida: bitta fayl, CSP faqat bitta `<style>` va bitta `<script>` uchun SHA-256 xeshlar bilan (`unsafe-inline` yo'q).
- Xavfsizlik: faylda faqat namunaviy qiymatlar (YOUR_API_KEY, media.example.com), ichki hostlar, portlar, yo'llar va deploy/backup/xavfsizlik tafsilotlari yo'q; CI natijani gitleaks bilan tekshiradi.

**Tayyor mezoni:** generator natijasi commit qilingan fayl bilan bir xil (CI); CI dev stackni ishga tushiradi, sahifadagi har bir curl misolini ajratib, test qiymatlari bilan ishga tushiradi — har biri hujjatdagi status kodini qaytaradi; asosiy API contract testlari o'tadi; Markdown konvertorining zararli kirish testlari o'tadi; gitleaks toza; skrinshotlar (desktop/mobil, yorug'/qorong'i) `docs/admin-screenshots/docs-html/` da; qarorlar ADR da.

---

## 16-bosqich. Doimiy yuklash menejeri va Finder uslubidagi fayl brauzeri

**Maqsad:** admin panelda sahifalar orasida yurganda yuklashlar to'xtamaydi, videolar va papkalar esa macOS Finder'dagi kabi bitta ro'yxatda sichqoncha va klaviatura bilan boshqariladi.

**Vazifalar:**
- Sahifasiz navigatsiya: admin ichidagi barcha havolalar va GET formalar uchun `hx-boost` — sahifa to'liq qayta yuklanmasdan almashadi; `<title>`, sidebar'dagi faol band, fokus va scroll to'g'ri yangilanadi; brauzerning orqaga/oldinga tugmalari ishlaydi (`hx-push-url`, tarixni tiklash). Admin'dan tashqari havolalar va chiqish odatdagidek qoladi. hx-boost orqali yuborilgan har bir so'rovda CSRF; rol tekshiruvlari o'zgarmaydi.
- Global yuklash menejeri: navbat mexanizmi Yuklash sahifasidan umumiy modulga ko'chiriladi, UI'si o'ng pastki burchakda suzuvchi vidjet sifatida chiqadi va `hx-preserve` (barqaror id) bilan sahifalar almashganda saqlanadi. Holatlar: yig'ilgan tugma ("3/21 · 42%"), ochilgan panel (har bir fayl progressi, tezlik, qolgan vaqt, hammasini to'xtatish/davom ettirish, xatolarni qayta urinish, bekor qilish, tugaganda "papkani ochish" havolasi) va kichraytirilgan. Mobilda asosiy tugmalarni yopmaydi (pastki xavfsiz hududdan yuqorida).
- Vidjet faqat faol, to'xtatilgan yoki xato bergan yuklashlar bo'lganda ko'rinadi; hammasi tugagach bir necha soniyadan keyin yo'qoladi (muvaffaqiyat xabari bilan). Faol yuklash bo'lsa, tabni yopish yoki sahifani qayta yuklashda `beforeunload` ogohlantirishi.
- Sahifa qayta yuklangandan keyin: "N ta yuklash uzildi — davom ettirish uchun xuddi shu fayllarni tanlang" ro'yxat bilan; davom ettirish serverdagi offsetdan (tus), tugagan baytlar qayta yuklanmaydi. Yuklash paytida sessiya muddati tugasa: sessiya yangilanadi yoki aniq xabar bilan to'xtatiladi; progress hech qachon jimgina yo'qolmaydi.
- Finder ro'yxati (Videolar sahifasi): papkalar va videolar bitta vertikal ro'yxatda; har bir papkada ochish uchbirchagi — ichidagilar shu joyda, chekinish bilan ochiladi (htmx bilan kerak bo'lganda yuklanadi), ochilgan papkalar foydalanuvchi bo'yicha eslab qolinadi. Ustunlar: nom (ikonka yoki poster miniatyurasi), davomiylik, hajm, holat belgisi, tillar (audio/subtitr), o'zgartirilgan sana; sarlavhani bosib saralash, papkalar har doim birinchi.
- Tanlash: bosish, Shift+bosish (oraliq), Cmd/Ctrl+bosish (bir nechta); klaviatura: strelkalar yuradi, O'ng/Chap — papkani ochish/yopish, Enter — ochish, Probel — tezkor ko'rish (kichik pleyer oynasi), Delete — tasdiqlash bilan o'chirish.
- Sudrab tashlash: videolar va papkalarni papkalar orasida ko'chirish (rol tekshiruvi bilan, papka o'z ichiga ko'chirilmaydi); OS'dan fayllarni papka ustiga tashlab, shu papkaga yuklash (yuklash menejeri orqali). O'ng tugma / "…" menyusi: ochish, nomini o'zgartirish, ko'chirish, embed havolasini nusxalash, shu yerga yuklash, o'chirish.
- Tepada yo'l (breadcrumb), qidiruv/filtr maydoni, shu ro'yxat va hozirgi ko'rinish (grid) orasida almashtirish — foydalanuvchi bo'yicha eslab qolinadi. Unumdorlik: uzun ro'yxatlar sahifalanadi/virtuallashtiriladi (5 000 ta element silliq), miniatyuralar kerak bo'lganda, qat'iy o'lchamda yuklanadi, sahifa siljimaydi. Mobilda: oddiy bosiladigan ro'yxat va "…" menyusi (hover yoki o'ng tugmaga bog'liq emas).
- Tasdiqlangan B palitrasi, Go shablonlari + htmx, qat'iy CSP, o'zbekcha (standart) va inglizcha.

**Tayyor mezoni:** 20 ta videoli ichma-ich papkani yuklash kamida 5 ta admin sahifasi bo'ylab yurganda va orqaga/oldinga bosilganda ham davom etadi — Chrome, Firefox va WebKit'da; sahifa qayta yuklanganda davom ettirish taklifi chiqadi va yuklash serverdagi offsetdan davom etadi; Finder ro'yxati faqat sichqoncha bilan ham, faqat klaviatura bilan ham ishlaydi; sudrab ko'chirish rollarni hurmat qiladi (viewer ko'chira olmaydi); 5 000 ta element silliq scroll qilinadi; rol/CSRF/tenantlararo testlar kengaytirilgan; skrinshotlar yangilangan (desktop/mobil, yorug'/qorong'i); ADR yozilgan.

---

## 17-bosqich. Bir nechta ko'rinish va vizual yangilanish

**Maqsad:** Videolar brauzerida to'rtta ko'rinish (Ro'yxat, Panjara, Ustunlar, Galereya), kartochka ustida sichqoncha yurganda kadrlar bo'ylab oldindan ko'rish va tiniq, o'qilishi oson yangilangan dizayn. 16-bosqich (Finder ro'yxati, hx-boost, yuklash vidjeti, ui_prefs) tugagandan keyin boshlanadi.

**Vazifalar:**
- To'rtta ko'rinish, asboblar panelida almashtirgich, foydalanuvchi bo'yicha `ui_prefs` da eslab qolinadi, tezkor tugmalar 1–4 (ro'yxat yoki panjara fokusda bo'lganda; maydonga yozilayotganda va modifikator bilan ishlamaydi — Cmd/Ctrl+1..4 brauzer tablari bilan to'qnashadi; egasi qarori 2026-12-12), asboblar panelidagi maslahatlarda ko'rsatiladi:
  - Ro'yxat — 16-bosqichdagi Finder ro'yxati, o'zgarishsiz.
  - Panjara/Ikonkalar — poster kartochkalari: nom, davomiylik belgisi, holat va til chiplari; o'lcham slayderi (S/M/L/XL); papkalar birinchi videolarining 2x2 poster mozaikasi bilan papka kartochkasi sifatida.
  - Ustunlar (Finder ustun ko'rinishi) — har bir papka darajasi o'ngda yangi ustunda ochiladi, oxirgi ustunda oldindan ko'rish paneli (poster, ma'lumotlar, tezkor amallar); gorizontal scroll, klaviatura bilan yurish.
  - Galereya — tepada katta oldindan ko'rish/pleyer, pastda scroll qilinadigan posterlar tasmasi, yon tomonda ma'lumotlar paneli.
  - To'rttalasida bir xil: tanlash, klaviatura navigatsiyasi, kontekst menyu, sudrab ko'chirish, fayl tashlab yuklash va rol tekshiruvlari.
- Posterlar mavjud `videos/<id>/poster.jpg` dan, imzolangan qisqa muddatli URL'lar bilan.
- Kadrlar bo'ylab oldindan ko'rish (panjara va galereya): worker har bir video uchun kadrlar listi (sprite sheet, har N soniyada bitta kichik JPEG/WebP kadr) va WebVTT indeks yaratadi, `videos/<id>/sprites/` ga yozadi; yangi videolar uchun avtomatik, mavjudlari uchun `mediactl sprites backfill` buyrug'i bilan (to'xtab qolsa davom ettiriladi). Kartochka ustida sichqoncha yurganda kadrlar almashadi. Pleyerdagi seek-bar ustidagi kadrlar keyinga qoldirildi (egasi qarori 2026-12-12): buning uchun o'z boshqaruv paneli kerak, u esa barcha tenantlarning ommaviy embed'ini o'zgartiradi — "Kelajakdagi bosqichlar"ga qarang; `thumbs.vtt` shu bosqichda yoziladi.
- Vizual yangilanish (tiniq va o'qilishi oson qoladi):
  - Sayqallangan kartochkalar, silliq hover/fokus o'tishlari, lazy-load paytida skeleton, 3D ikonkali bo'sh holatlar, chiroyliroq holat belgilari, ishlov berilayotgan videolar uchun progress halqasi.
  - Ixtiyoriy yengil "shisha" effekti (backdrop blur) FAQAT suzuvchi qatlamlarda: scroll qilinganda yuqori asboblar paneli (o'lchovdan keyin blur'siz qoldirildi — Firefox'da panjarani silliqlikdan chiqardi; egasi qoidasi 2026-12-12, raqamlar ADR 0017 da), kontekst menyu, yuklash vidjeti, modal oynalar va tezkor ko'rish oynasi. Matn yoki jadval orqasida hech qachon blur yo'q; AA kontrast saqlanadi; `backdrop-filter` qo'llab-quvvatlanmasa yoki `prefers-reduced-transparency` yoqilgan bo'lsa — oddiy to'q fon; `prefers-reduced-motion` hurmat qilinadi.
  - Yorug' va qorong'i mavzu ikkalasi ham sayqallanadi; zich/qulay (compact/comfortable) almashtirgichi.
- Unumdorlik: posterlar va sprite'lar qat'iy o'lchamda, kerak bo'lganda yuklanadi (sahifa siljimaydi), 16-bosqichdagi kabi 200 talik sahifalash, har bir ko'rinishda 5 000 ta element silliq.
- Dizayn tasdig'i bosqichi: avval Videolar sahifasida yangilangan uslubda faqat Panjara va Galereya qilinadi, skrinshotlar (desktop + mobil, yorug' + qorong'i) `docs/admin-screenshots/v3-preview/` ga saqlanadi va qolganini qilishdan oldin egasining tasdig'i kutiladi.
- Tasdiqlangan B palitrasi, Go shablonlari + htmx (hx-boost), qat'iy CSP, o'zbekcha (standart) va inglizcha.

**Tayyor mezoni:** to'rttala ko'rinish Chrome, Firefox va WebKit'da sichqoncha va klaviatura bilan ishlaydi; kadrlar bo'ylab oldindan ko'rish yangi va backfill qilingan videolarda ishlaydi; kontrast tekshiruvlari ikkala mavzuda o'tadi; yangi endpointlar rol/CSRF/tenantlararo testlar bilan qoplangan; skrinshotlar yangilangan; ADR yozilgan.

---

## 18-bosqich. HLS havolalarini himoyalash

**Maqsad:** imzolangan HLS havolalari faqat bizning pleyerimiz yuklaganda ishlaydi — havola to'g'ridan-to'g'ri ochilganda yoki boshqa sayt/vosita ishlatganda ishlamaydi. Bu tasodifiy ulashishni to'xtatadi, qat'iy yuklab oluvchilarni emas: ular uchun javob — DRM (egasi talabi 2026-12-12).

**Vazifalar:**
- nginx'da `/hls/` uchun Fetch Metadata tekshiruvi:
  - faqat `Sec-Fetch-Site: same-origin` (embed sahifasining o'z origin'i) va `Sec-Fetch-Dest` qiymati `empty`, `video`, `audio` yoki `track` bo'lsa ruxsat;
  - `Sec-Fetch-Site: none`/`cross-site` va `Sec-Fetch-Dest: document`/`iframe` — 403;
  - Fetch Metadata headerlari yo'q so'rovlar (Safari < 16.4, iOS'ning native media stack'i, native ilovalar, curl/VLC) faqat API orqali beriladigan alohida "app" turidagi playback token bilan o'tadi, aks holda 403;
  - butun tekshiruv — tenant sozlamasi `hls_origin_lock`: standart O'CHIQ, faqat platform_admin o'zgartiradi, audit'ga yoziladi. iOS Safari'ning native HLS'i (AVFoundation) bu headerlarni yubormasligi mumkin: haqiqiy iPhone'da tekshirilmaguncha production'da o'chiq turadi (egasi vazifasi);
  - Kinescope bilan mos doimiy `hls_link` o'zining mavjud tenant sozlamasiga bo'ysunadi va bu tekshiruv bilan qulflanmaydi (compat mijozlari o'z pleyerlaridan foydalanishi mumkin) — hujjatlashtiriladi;
  - 403 javoblarida ham CORS headerlari qoladi; mavjud token va muddat tekshiruvlari o'zgarmaydi.
- Qisqa muddatli playback tokenlar va avtomatik yangilash: HLS havolasining standart muddati 10 daqiqa (sozlanadi); embed pleyer muddat tugashidan oldin embed sahifasidan yangi token oladi va ko'rinadigan uzilishsiz ijroni davom ettiradi (hls.js va native Safari yo'llari). Embed token tomoshabinga bog'langanicha qoladi.
- Testlar: har bir header kombinatsiyasi va sozlamaning ikkala qiymati uchun curl bilan Go/nginx integratsion testlari; Chrome, Firefox va WebKit'da Playwright: ijro kamida 2 ta token yangilanishidan keyin ham davom etadi; master.m3u8 yangi tabda to'g'ridan-to'g'ri ochilsa 403 (sozlama yoqilgan); boshqa origin'dagi hls.js nusxalangan URL bilan 403 oladi (sozlama yoqilgan); sozlama o'chiq bo'lsa hammasi avvalgidek ijro etiladi.
- Mijozlar hujjati (qaysi mijozlarga "app" token turi kerak) va ADR: kelishuvlar — tasodifiy ulashish to'xtaydi, qat'iy yuklab oluvchilar emas; ular uchun javob — DRM.
- MyRobo VPS'iga tegilmaydi: nginx o'zgarishlari (17-bosqichdagi sprite fayllari bilan birga) aniq diff, qo'llash va orqaga qaytarish buyruqlari bilan egaga beriladi, egasi `main` ga birlashtirgandan keyin o'zi qo'yadi.

**Tayyor mezoni:** yuqoridagi testlar uchala brauzerda o'tadi; sozlama o'chiq bo'lganda mavjud pleyer va compat testlari o'zgarishsiz o'tadi; mijozlar hujjati va ADR yozilgan; nginx diff va buyruqlar egaga berilgan.

---

## Kelajakdagi bosqichlar

Hali navbatga qo'yilmagan; boshlashdan oldin raqam beriladi va reja tasdiqlanadi.

### Pleyer: o'z boshqaruv paneli va seek-bar ustidagi kadrlar

**Maqsad:** seek-bar ustida sichqoncha yoki barmoq turgan joydagi kadr ko'rinadi (17-bosqichdan ko'chirildi, egasi qarori 2026-12-12).

**Nega alohida:** embed pleyer brauzerning o'z boshqaruv elementlaridan foydalanadi, sahifa ularning seek-bar'i ustiga chiza olmaydi. O'z boshqaruv paneli esa barcha tenantlar uchun ommaviy embed'ni o'zgartiradi.

**Vazifalar:**
- O'z boshqaruv paneli: ijro/pauza, seek-bar, vaqt, ovoz, tezlik, sifat, audio va subtitr menyulari (13-bosqich), to'liq ekran (iOS native fullscreen bilan), klaviatura va ekran o'quvchilar, mobil qurilmalar.
- Seek-bar ustidagi kadrlar 17-bosqichda yoziladigan `thumbs.vtt` va sprite'dan.
- Kinescope bilan mos IFrame API (14-bosqich) va mavjud embed parametrlari o'zgarishsiz ishlaydi.

**Tayyor mezoni:** Chrome, Firefox, WebKit va haqiqiy iPhone'da sichqoncha, klaviatura va sensor bilan ishlaydi; mavjud pleyer e2e testlari o'tadi; ADR yozilgan.

---

## Qo'shimcha ishlar (follow-up, bosqichlarga kirmaydi)

1–3-bandlar 16–18-bosqichlarni production'ga chiqarishda topildi (2026-12-13, image'lar `sha-108522f`), 4–6-bandlar — 19-bosqich ko'rib chiqishida. Har biri alohida kichik o'zgarish va 19-bosqichga kirmaydi; boshlashdan oldin reja tasdiqlanadi.

### 1. Watchtower va migratsiyalar

**Muammo:** watchtower konteynerlarni Docker API orqali qayta yaratadi: `depends_on` ga amal qilmaydi va bir martalik `migrate` ni ishga tushirmaydi. api'dagi `post-update` hook (`mediactl migrate up`) yangi API ishga tushgandan **keyin** ishlaydi, shu oraliqda yangi kod eski sxema bilan ishlaydi (shuning uchun reliz watchtower to'xtatilib, `docker compose up` bilan qilindi).

**Vazifalar:**
- API va worker bazadagi sxema o'zlari kutganidan (ichiga joylangan eng yangi migratsiyadan) eski bo'lsa ishga tushmaydi: aniq log yozib, nol bo'lmagan kod bilan chiqadi.
- Compose'da `migrate` bir martalik service bo'lib qoladi, api va worker unga `depends_on: {condition: service_completed_successfully}` bilan bog'lanadi. Repodagi `docker-compose.yml` va serverdagi compose faylida bu allaqachon bor; `deploy/stack.yml` ham tekshiriladi (Swarm `depends_on` ni bilmaydi, u yerda himoya — sxema tekshiruvi).
- Rejada hal qilinadi: avtomatik deploy'da migratsiya qayerda ishlaydi. Sxema tekshiruvi bilan migratsiyali watchtower yangilanishida yangi API ishga tushmaydi, `post-update` hook esa ishlamayotgan konteynerda bajarilmaydi. Variantlar: API image'i so'rovlarga javob berishdan oldin `mediactl migrate up` ni Postgres advisory lock bilan bajaradi yoki api/worker watchtower'dan chiqariladi va faqat `docker compose up -d` bilan chiqariladi.
- Deploy runbook (`docs/deploy.md`): reliz tartibi (migratsiya, keyin api/worker, keyin nginx), watchtower qanday sozlangani (u faqat serverdagi compose faylida, repoda yo'q) va migratsiyali reliz qadamlari.

**Tayyor mezoni:** eski sxemaga qarshi ishga tushirilgan API va worker testda aniq xabar bilan chiqadi; yangi migratsiyali avtomatik deploy lokal stack'da sinalgan va yangi API migratsiyadan oldin hech qachon so'rovlarga javob bermaydi; runbook yangilangan.

### 2. INFRA_TAG uchun alohida texnik xizmat

**Holat:** production'da `INFRA_TAG=sha-2485204` (Postgres 18.7, Loki 3.6.23). `main` dan qurilgan image'larda Loki 3.7.11 (Trivy topgan CVE-2026-85280 tuzatilgan) va yangilangan Alpine paketlari bor. Postgres image'i `postgres:18-alpine` dan quriladi, shuning uchun yangi 18.x minor versiyasi ham kelishi mumkin (`pg_upgrade` kerak emas, faqat qayta ishga tushirish).

**Vazifalar:** Postgres qayta ishga tushadi, shuning uchun ish tungi oynada qilinadi (ijro trafigi faqat kunduzi): avval `pg_dump -Fc` backup (hajmi > 0) va `.env` nusxasi, keyin `INFRA_TAG` yangilanib `postgres`, `pg-backup` va `loki` qayta yaratiladi. Orqaga qaytarish — eski teg.

**Tayyor mezoni:** production yangi `INFRA_TAG` da; Postgres healthy (versiyasi PROGRESS'ga yozilgan), Loki tayyor va loglarni qabul qilyapti; qayta ishga tushirishdan keyin api/worker loglarida xato yo'q.

### 3. Reliz test videosini o'chirish

Demo tenant'dagi "release-check 1080p (Phase 16-18)" (`ff408229-0567-4309-acb5-a4cbff67d495`, manbasi 101,6 MB) 2026-12-13 dagi reliz tekshiruvida yuklangan. Kerak bo'lmay qolganda o'chiriladi: admin panelda yoki Demo kaliti bilan `DELETE /v1/videos/ff408229-0567-4309-acb5-a4cbff67d495`.

### 4. Kirish cheklovi: hisob va IP bo'yicha

**Muammo:** kirish, 2FA kodi va taklifni qabul qilish faqat IP bo'yicha cheklangan: 10 ta urinish, keyin har 90 soniyada bittadan, muvaffaqiyatli urinishlar ham sanaladi (jarayon xotirasida). Bitta NAT ortidagi maktab yoki ofisda bir necha kishi parolni xato tersa, hamma kutib qoladi; ko'p IP'dan bitta hisobga qilingan urinishlar esa hisob bo'yicha cheklanmaydi.

**Vazifalar:**
- Ikki cheklov birga ishlaydi:
  - hisob bo'yicha (kichik harfli e-mail; mavjud bo'lmagan e-mail ham xuddi shunday sanaladi, javob va vaqt bir xil — hisob borligi oshkor bo'lmaydi): faqat muvaffaqiyatsiz urinishlar sanaladi, blok vaqtinchalik (daqiqalar), doimiy emas; 2FA kodi uchun hisob bo'yicha alohida cheklov;
  - IP bo'yicha yuqoriroq chegara — NAT ortidagi maktab va ofislar uchun; taklifni qabul qilish shu IP cheklovida qoladi (token tasodifiy).
- Chegaralar env'dan sozlanadi, standart qiymatlar hujjatlashtiriladi.
- 429 javobi va `Retry-After` hozirgidek; audit'dagi `login.rate_limited` yozuvida qaysi cheklov ishlagani (hisob yoki IP) ko'rinadi.
- Rejada hal qilinadi: cheklovlar jarayon xotirasida qoladimi (bir nechta api nusxasida N×) yoki Postgres'ga ko'chadimi.
- Testlar (soat almashtiriladi): bitta IP'dan ko'p hisob yuqori IP chegarasigacha o'tadi; ko'p IP'dan bitta hisob hisob chegarasida to'xtaydi; mavjud va mavjud bo'lmagan e-mail bir xil javob oladi; to'g'ri parol bilan kirish hisob hisoblagichini oshirmaydi; 2FA va taklif yo'llari.

**Tayyor mezoni:** yuqoridagi testlar o'tadi; env o'zgaruvchilari va standart qiymatlar hujjatda; ADR yozilgan.

### 5. `main` tarixining hajmi (qayd etildi, hozir qayta yozilmaydi)

**Holat:** `main` ning yangi kloni `git gc --prune=now` dan keyin `size-pack` 260,99 MiB (2026-12-14, `108522f`). Shundan 254 MiB — 10–17-bosqichlarda commit qilingan PNG skrinshotlar: 235 MiB i `docs/admin-screenshots/v2` va `v2-preview` da; 173 MiB i faqat tarixda (keyin almashtirilgan yoki o'chirilgan versiyalar), 81 MiB i hozir ham daraxtda. Kod va `testdata` videolari birgalikda ~7 MiB. 19-bosqich bu hajmga deyarli qo'shmaydi (push ~1 MiB): skrinshotlarning to'liq to'plami CI artifact'i, git'da faqat 8 ta asosiy sahna (WebP).

**Qaror (egasi, 2026-12-14):** `main` tarixi hozir qayta yozilmaydi, faqat qayd etiladi. Keyinroq kerak bo'lsa — alohida reja bilan: qayta yozish force-push talab qiladi, barcha klonlar va ochiq branch'lar qaytadan olinadi yoki rebase qilinadi.

### 6. Pleyer QoE: tark etilayotgan sahifaning xatolari

**Muammo:** embed pleyer hls.js'ning har bir xatosini QoE beacon'iga yozadi (`web/embed/player.js`: hls.js `ERROR` handler'i `qoe.errors` ga qo'shadi) va beacon'ni `pagehide` da ham yuboradi. Safari (WebKit) yoki Firefox'da playlist yoki segment yuklanayotganda sahifani tark etgan tomoshabin ijroda bo'lmagan bitta-ikkita non-fatal `networkError` yuboradi: brauzer tark etilayotgan sahifaning yuklamalarini bekor qiladi, hls.js esa buni tarmoq xatosi deb biladi. Ular `media_qoe_errors_total` ni va dashboard'dagi "Player errors" panelini ifloslaydi; `PlayerFatalErrors` alert'i faqat fatal xatolarni sanaydi. 19-bosqich ko'rib chiqishida topildi.

**Vazifa:** sahifa tark etilayotganda bekor qilingan yuklamalarning (status 0) xatolari oxirgi beacon'ga kirmaydi; haqiqiy tarmoq xatolari (masalan, segment 404 yoki 5xx) hozirgidek sanaladi.

**Qachon:** 19-bosqich `main` ga merge qilinib, barqaror ishlagandan keyin; alohida kichik branch va PR'da, chunki o'zgarish barcha tenantlarning ommaviy embed pleyeriga tegadi (egasi, 2026-12-14).

**Tayyor mezoni:** Chrome, Firefox va WebKit'da playlist ochiq ushlab turilganda sahifadan chiqqan tomoshabinning beacon'ida bunday xato yo'q (e2e, deterministik); haqiqiy tarmoq xatosi hamon sanaladi; `player_e2e` va `hls_lock_e2e` o'tadi.

---

## Ishlash bo'yicha maslahatlar

1. Ishni boshlashdan oldin `docs/ARCHITECTURE.md` ni o'qing.
2. Har bir bosqichni **reja rejimida (plan mode)** boshlang va rejani o'qib, keyin tasdiqlang.
3. Bitta sessiya = bitta bosqich. Bosqich tugagach commit qiling va yangi sessiya oching.
4. Har doim test so'rang va o'zingiz ishga tushirib ko'ring. "Tayyor mezoni"ni o'zingiz tekshirasiz.
5. Xavfsizlikka oid kodni (auth, token, nginx secure_link, ffmpeg chaqiruvlari) qatorma-qator o'zingiz o'qib chiqing.
6. Muhim qarorlarni `docs/adr/` ga qisqa yozib boring (nega River, nega localfs va hokazo).
