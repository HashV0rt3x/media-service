package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	langpkg "media-service/internal/lang"
	adminassets "media-service/web/admin"
)

// Languages: Uzbek (Latin, default) and English.
const defaultLang = "uz"

// UI strings. (gosec G101 flags keys like "login.password": these are labels, not credentials.)
var messages = map[string]map[string]string{ // #nosec G101
	"uz": { // #nosec G101 -- UI labels, not credentials
		"nav.label": "Asosiy menyu", "nav.overview": "Umumiy ko'rinish", "nav.videos": "Videolar", "nav.upload": "Yuklash",
		"nav.tenants": "Tenantlar", "nav.apikeys": "API kalitlar", "nav.webhooks": "Webhook'lar", "nav.audit": "Audit jurnali",
		"nav.account": "Hisob", "nav.logout": "Chiqish",
		"common.actions":   "Amallar",
		"tenants.subtitle": "Mijoz tizimlari, ularning cheklovlari va embed domenlari",
		"keys.subtitle":    "Tenantlar API orqali ulanadigan kalitlar (faqat xeshi saqlanadi)", "audit.subtitle": "Admin paneldagi barcha muhim amallar",
		"users.tenant_hint": "Platforma admini uchun tenant tanlanmaydi (e'tiborga olinmaydi).", "nav.users": "Foydalanuvchilar", "users.subtitle": "Admin panelga kiradigan odamlar va ularning rollari",
		"users.create": "Foydalanuvchini taklif qilish", "users.create_help": "Foydalanuvchi bir martalik havola orqali o'z parolini o'zi o'rnatadi va ikki bosqichli tasdiqlashni yoqadi. Havola 48 soat amal qiladi.",
		"users.invite_title": "Taklif havolasi", "users.invite_help": "Havolani foydalanuvchiga xavfsiz kanal orqali yuboring. U faqat bir marta ishlaydi va boshqa ko'rsatilmaydi.",
		"users.invite_expires": "Amal qilish muddati", "users.roles": "Rollar", "col.email": "Email", "col.role": "Rol", "col.user": "Foydalanuvchi",
		"col.last_login": "Oxirgi kirish", "col.2fa": "2FA", "common.never": "hech qachon", "common.yes": "ha", "common.no": "yo'q",
		"role.platform_admin": "Platforma admini", "role.tenant_admin": "Tenant admini", "role.tenant_editor": "Muharrir", "role.tenant_viewer": "Kuzatuvchi",
		"role.platform_admin_help": "Barcha tenantlar, tenant sozlamalari va barcha foydalanuvchilar.",
		"role.tenant_admin_help":   "O'z tenanti: videolar, yuklash, papkalar, API kalitlar, webhook'lar, foydalanuvchilar, audit.",
		"role.tenant_editor_help":  "O'z tenanti: videolarni yuklash, papkalar, qayta urinish va o'chirish.",
		"role.tenant_viewer_help":  "O'z tenanti: faqat ko'rish (videolar va papkalar).",
		"ustatus.active":           "faol", "ustatus.invited": "taklif yuborilgan", "ustatus.invite_expired": "taklif muddati o'tgan", "ustatus.disabled": "bloklangan",
		"user.role_change": "Rolni o'zgartirish", "user.disable": "Bloklash", "user.enable": "Faollashtirish", "user.reset_2fa": "2FA ni bekor qilish",
		"user.reinvite": "Yangi taklif havolasi", "user.access": "Kirish huquqi", "user.security": "Xavfsizlik",
		"user.disable_confirm":   "Foydalanuvchini bloklaysizmi? Uning barcha sessiyalari yopiladi.",
		"user.reset_2fa_confirm": "Foydalanuvchining 2FA sozlamasini bekor qilasizmi? Keyingi kirishda uni qayta yoqishi kerak bo'ladi.",
		"user.self_note":         "Bu sizning hisobingiz: rol, bloklash va 2FA bu yerda o'zgartirilmaydi.",
		"user.platform_note":     "Platforma admini rolini o'zgartirib bo'lmaydi. Tenant foydalanuvchisi kerak bo'lsa, yangi foydalanuvchi taklif qiling.",
		"user.reset_2fa_help":    "Telefon yo'qolsa: 2FA bekor qilinadi, foydalanuvchi keyingi kirishda uni qayta yoqadi.",
		"invite.title":           "Taklifni qabul qilish", "invite.help": "Admin panelga kirish uchun o'z parolingizni o'rnating. Keyingi qadamda ikki bosqichli tasdiqlashni yoqasiz.",
		"invite.password": "Yangi parol", "invite.confirm": "Parolni tasdiqlang", "invite.submit": "Parolni o'rnatish",
		"invite.err_invalid":  "Taklif havolasi noto'g'ri, ishlatilgan yoki muddati o'tgan. Adminingizdan yangi havola so'rang.",
		"invite.err_password": "Parol talablarga mos emas (12–256 belgi) yoki tasdiq bir xil emas.", "invite.nojs": "Bu sahifa uchun JavaScript yoqilgan bo'lishi kerak.",
		"ok.user_invited": "Foydalanuvchi yaratildi. Taklif havolasini nusxalab, unga yuboring.", "ok.invite_accepted": "Parol o'rnatildi. Endi ikki bosqichli tasdiqlashni yoqing.",
		"err.email_taken": "Bu email bilan foydalanuvchi allaqachon mavjud.", "err.last_admin": "Bu oxirgi faol admin — avval boshqa adminni tayinlang.",
		"err.self": "O'z hisobingizda bu amalni bajarib bo'lmaydi.", "err.forbidden": "Bu sahifa yoki amal uchun ruxsatingiz yo'q.",
		"account.role": "Rol", "account.tenant": "Tenant", "account.2fa_required": "Hisobingiz uchun ikki bosqichli tasdiqlash majburiy — uni o'chirib bo'lmaydi.",
		"folders.root": "Barcha videolar", "folders.new": "Yangi papka", "folders.name": "Papka nomi", "folders.rename": "Nomini o'zgartirish",
		"folders.move": "Ko'chirish", "folders.move_to": "Qayerga", "folders.root_option": "— Ildiz (eng yuqori daraja) —", "folders.delete": "Papkani o'chirish",
		"folders.delete_title": "Papkani o'chirish", "folders.delete_empty": "Papka bo'sh. O'chirilsinmi?",
		"folders.delete_warn":    "Bu papka ichida %d ta papka va %d ta video bor. Ularning hammasi o'chiriladi (videolar ham, ularning fayllari ham).",
		"folders.delete_confirm": "Ha, hammasini o'chirish", "folders.cancel": "Bekor qilish", "folders.empty": "Bu papka bo'sh.",
		"folders.items": "%d ta video · %d ta papka", "folders.pick_tenant": "Papkalarni ko'rish uchun tenantni tanlang.",
		"folders.manage": "Papka amallari", "col.folder": "Papka",
		"err.folder_name": "Papka nomi noto'g'ri (1–255 belgi, / va \\ belgilarisiz).", "err.folder_exists": "Bu joyda shunday nomli papka allaqachon bor.",
		"err.folder_depth": "Papkalar juda chuqur (eng ko'pi 20 daraja).", "err.folder_cycle": "Papkani o'zining ichiga ko'chirib bo'lmaydi.",
		"upload.drop": "Fayl yoki papkani shu yerga tashlang", "upload.drop_help": "Papka tuzilishi saqlanadi, video nomi fayl nomidan olinadi. Yuklash uzilsa, to'xtagan joyidan davom etadi.",
		"upload.choose": "Fayllarni tanlash", "upload.choose_folder": "Papkani tanlash", "upload.formats": "MP4, MOV, MKV, WebM, AVI, M4V, MPEG, TS, 3GP, WMV, FLV",
		"upload.open_folder": "Papkani ochish", "upload.dest_now": "Fayllar shu yerga tushadi:", "upload.dest_folder": "Papka",
		"upload.destination": "Qayerga", "upload.folder_hint": "Tashlangan papkalar shu papka ichida xuddi shunday tuzilma bilan yaratiladi.",
		"upload.queue": "Yuklash navbati", "upload.pause_all": "Hammasini to'xtatish", "upload.resume_all": "Davom ettirish",
		"upload.retry_failed": "Xatolarni qayta urinish", "upload.clear_done": "Tugaganlarni tozalash", "upload.overall": "Umumiy jarayon",
		"upload.progress": "{pct}% · {sent} / {total}", "upload.eta": "~{eta} qoldi",
		"upload.cancel": "Bekor qilish", "upload.cancel_all": "Hammasini bekor qilish", "upload.cancel_all_confirm": "{n} ta yuklash bekor qilinsinmi? Tugallanmagan videolar o'chiriladi.", "upload.other_tab": "Bu fayl boshqa oynada yuklanmoqda — kutilmoqda…",
		"upload.st_queued": "navbatda", "upload.st_creating": "tayyorlanmoqda", "upload.st_uploading": "yuklanmoqda", "upload.st_paused": "to'xtatilgan",
		"upload.st_done": "yuklandi", "upload.st_failed": "xato", "upload.st_skipped": "o'tkazib yuborildi", "upload.st_waiting": "faylni qayta tanlang",
		"upload.st_duplicate": "nom takrorlangan", "upload.summary": "{done} / {total} yuklandi · {skipped} o'tkazib yuborildi · {failed} xato",
		"upload.waiting_note": "{n} ta fayl sahifa yangilangani uchun to'xtadi. Xuddi shu fayllar yoki papkani qayta tanlang (yoki tashlang) — yuklash to'xtagan joyidan davom etadi.",
		"upload.dup_title":    "Bunday nomli video bor", "upload.dup_text": "“{name}” nomli video bu papkada allaqachon bor. Nima qilamiz?",
		"upload.dup_all": "Qolgan takrorlarga ham qo'llash", "upload.dup_skip": "O'tkazib yuborish", "upload.dup_replace": "Almashtirish", "upload.dup_keep": "Ikkalasini saqlash",
		"upload.dup_skipped": "takrorlangani uchun o'tkazib yuborildi", "upload.already": "allaqachon yuklangan", "upload.not_video": "video fayl emas", "upload.retry": "Qayta urinish",
		"nav.skip": "Asosiy qismga o'tish", "nav.open_menu": "Menyuni ochish", "nav.close_menu": "Menyuni yopish",
		"nav.collapse": "Yon panelni yig'ish", "nav.sec_content": "Kontent", "nav.sec_manage": "Boshqaruv",
		"nav.expand": "Yon panelni ochish", "nav.collapse_short": "Yig'ish",
		"theme.label": "Mavzu", "theme.system": "Tizim", "theme.light": "Yorug'", "theme.dark": "Qorong'i",
		"account.interface": "Interfeys", "lang.label": "Til",
		"ov.subtitle": "Tizim holati bir qarashda", "videos.subtitle": "Barcha tenantlarning videolari",
		"videos.none_help": "Filtrlarni o'zgartiring yoki yangi video yuklang.",
		"login.title":      "Admin panelga kirish", "login.email": "Email", "login.password": "Parol", "login.submit": "Kirish",
		"login.welcome": "Xush kelibsiz", "login.back": "Orqaga",
		"login.hint":        "Bir necha marta noto'g'ri urinishdan keyin hisob 15 daqiqaga bloklanadi.",
		"login.err_invalid": "Kirish amalga oshmadi: email yoki parol noto'g'ri, yoki hisob vaqtincha bloklangan.",
		"login.err_rate":    "Juda ko'p urinish. Birozdan keyin qayta urinib ko'ring.",
		"totp.title":        "Ikki bosqichli tasdiqlash", "totp.help": "Autentifikator ilovasidagi 6 xonali kodni kiriting.",
		"totp.code": "Kod", "totp.submit": "Tasdiqlash", "totp.err_invalid": "Kod noto'g'ri yoki muddati o'tgan.",

		"err.title": "Xatolik", "err.back": "Bosh sahifaga qaytish", "err.not_found": "Sahifa yoki obyekt topilmadi.",
		"err.method": "Bu amal bu manzilda ruxsat etilmagan.", "err.internal": "Ichki xatolik. Iltimos, qayta urinib ko'ring.",
		"err.csrf":            "So'rov rad etildi (CSRF tekshiruvi). Sahifani yangilab, qayta urinib ko'ring.",
		"err.unauthenticated": "Avval tizimga kiring.", "err.invalid": "Ma'lumotlar noto'g'ri. Maydonlarni tekshiring.",
		"err.source_missing": "Asl fayl o'chirilgan — qayta transkodlab bo'lmaydi.", "err.state": "Videoning hozirgi holatida bu amal mumkin emas.",
		"err.session_expired": "Sessiya muddati tugadi. Qayta kiring.", "err.2fa_required": "Davom etish uchun ikki bosqichli tasdiqlashni yoqing.",
		"err.logo":     "Logotipni saqlab bo'lmadi (faqat PNG, ≤ 2 MB, ≤ 2048×2048; parametrlarni tekshiring).",
		"err.password": "Parol o'zgartirilmadi: joriy parol noto'g'ri, yangi parol juda qisqa yoki tasdiq mos emas.",
		"err.totp":     "Kod yoki parol noto'g'ri.",

		"ok.saved": "Saqlandi.", "ok.created": "Yaratildi.", "ok.revoked": "Kalit bekor qilindi.", "ok.deleted": "O'chirildi.",
		"ok.retried": "Qayta transkodlash navbatga qo'yildi.", "ok.resent": "Qayta yuborish navbatga qo'yildi.",
		"ok.logo_set": "Logotip saqlandi. U yangi transkodlanadigan videolarga qo'llanadi.", "ok.logo_cleared": "Logotip olib tashlandi.",
		"ok.password": "Parol o'zgartirildi. Boshqa sessiyalar yopildi.", "ok.2fa_on": "Ikki bosqichli tasdiqlash yoqildi.",
		"ok.2fa_off": "Ikki bosqichli tasdiqlash o'chirildi.", "ok.logged_out": "Tizimdan chiqdingiz.",

		"common.none": "Hech narsa yo'q.", "common.all": "Hammasi", "common.create": "Yaratish", "common.save": "Saqlash",
		"common.delete": "O'chirish", "common.copy": "Nusxalash", "common.filter": "Filtrlash", "common.search": "Qidirish",
		"common.from": "Dan", "common.to": "Gacha", "common.older": "Eskiroqlar",

		"col.status": "Holat", "col.count": "Soni", "col.queue": "Navbat", "col.state": "Holat", "col.video": "Video",
		"col.tenant": "Tenant", "col.reason": "Sabab", "col.when": "Vaqt", "col.name": "Nomi", "col.domains": "Domenlar",
		"col.videos": "Videolar", "col.storage": "Joy", "col.keys": "Faol kalitlar", "col.created": "Yaratilgan",
		"col.updated": "Yangilangan", "col.title": "Sarlavha", "col.duration": "Davomiyligi", "col.size": "Hajmi",

		"status.created": "Yaratilgan", "status.uploading": "Yuklanmoqda", "status.uploaded": "Yuklangan",
		"status.processing": "Qayta ishlanmoqda", "status.ready": "Tayyor", "status.failed": "Xato",
		"status.partial": "Qisman", "status.deleted": "O'chirilgan",
		"wh.pending": "kutilmoqda", "wh.succeeded": "yetkazildi", "wh.failed": "xato",

		"ov.videos": "Videolar", "ov.failures24h": "Xatolar (24 soat)", "ov.queue_waiting": "Navbatda kutayotgan",
		"ov.storage": "Band joy", "ov.hls": "HLS", "ov.sources": "asl fayllar", "ov.tenants": "Tenantlar",
		"ov.active_keys": "faol API kalit", "ov.by_status": "Holat bo'yicha videolar", "ov.queue": "Ish navbati",
		"ov.queue_empty": "Navbat bo'sh.", "ov.recent_failures": "So'nggi xatolar (24 soat)", "ov.no_failures": "So'nggi 24 soatda xato yo'q.",
		"ov.dashboards": "Grafana dashboardlari", "ov.grafana_pilot": "Pilot ko'rsatkichlari", "ov.grafana_alerts": "Ogohlantirishlar",
		"ov.grafana_logs": "Loglar (Loki)",

		"tenant.create": "Yangi tenant", "tenant.domains": "Embed uchun ruxsat etilgan domenlar",
		"tenant.domains_hint": "Har qatorda bitta: myrobo.uz yoki *.myrobo.uz", "tenant.max_upload_gb": "Bitta fayl maks. hajmi (GB)",
		"tenant.max_duration_min": "Video maks. davomiyligi (daqiqa)", "tenant.quota_gb": "Umumiy kvota (GB)",
		"tenant.settings": "Sozlamalar", "tenant.of_quota": "kvotadan", "tenant.logo": "Videoga tushiriladigan logotip",
		"tenant.logo_help": "Ixtiyoriy. PNG logotip barcha yangi videolarga tushiriladi (mavjud videolar qayta kodlanmaydi).",
		"tenant.logo_file": "PNG fayl", "tenant.logo_position": "Joylashuvi", "tenant.logo_opacity": "Shaffoflik (0–1)",
		"tenant.logo_scale": "O'lcham (video kengligiga nisbatan)", "tenant.logo_upload": "Yuklash", "tenant.logo_replace": "Almashtirish",
		"tenant.logo_clear": "Logotipni olib tashlash", "tenant.logo_clear_confirm": "Logotipni olib tashlaysizmi?",

		"keys.created_title": "Yangi API kalit", "keys.created_help": "Kalitni hozir xavfsiz joyga saqlang — u boshqa ko'rsatilmaydi.",
		"keys.prefix": "Prefiks", "keys.last_used": "Oxirgi ishlatilgan", "keys.revoked": "bekor qilingan", "keys.active": "faol",
		"keys.revoke": "Bekor qilish", "keys.revoke_confirm": "Bu kalitni bekor qilasizmi? Uni ishlatayotgan tizimlar ishlamay qoladi.",
		"keys.create":  "Kalit yaratish",
		"compat.title": "Moslik API tokenlari", "compat.help": "UUID ko'rinishidagi tokenlar boshqa video platformadan ko'chib o'tgan mijozlar uchun (moslik API). Faqat xeshi saqlanadi, token bir marta ko'rsatiladi.",
		"compat.created_title": "Yangi moslik API tokeni", "compat.create": "Token yaratish", "compat.scopes": "Ruxsatlar",
		"compat.scope_read": "O'qish", "compat.scope_write": "Yozish", "compat.scope_delete": "O'chirish",
		"compat.settings": "Moslik API sozlamalari", "compat.settings_help": "Faqat moslik API'siga ta'sir qiladi; asosiy API va pleyer o'zgarmaydi.",
		"compat.strict_done": "Barcha sifatlar tayyor bo'lgandagina \"done\" holati", "compat.strict_done_hint": "O'chiq bo'lsa, video birinchi sifat bilan ijro etila boshlashi bilan \"done\" bo'ladi (progress 100 dan kichik).",
		"compat.tokenless": "Moslik pleyerida tokensiz sahifalar", "compat.tokenless_hint": "Yoqilsa, \"anywhere\" videolar to'g'ridan-to'g'ri havola orqali ham, domen ro'yxatli videolar faqat shu domenlardagi iframe ichida tokensiz ijro etiladi. Tomoshabin nomli watermark bo'lmaydi (faqat kompaniya nomi/logotipi). Faqat platforma administratori o'zgartiradi.",
		"compat.stable_hls": "Doimiy hls_link", "compat.stable_hls_hint": "Yoqilsa, hls_link o'zgarmaydigan manzil bo'ladi va har so'rovda yangi imzolangan havolaga yo'naltiradi. Havolani bilgan har kim videoni ko'ra oladi — ADR 0013 ga qarang.",

		"videos.search_ph": "Sarlavha yoki ID", "videos.include_deleted": "O'chirilganlarni ham", "videos.none": "Videolar topilmadi.",
		"videos.more_filters": "Filtrlar", "videos.filters_on": "tanlangan",
		"video.failure": "Xato sababi", "video.preview_help": "15 daqiqalik imzolangan havola orqali ko'rish; watermark — sizning emailingiz.",
		"video.no_preview": "Ko'rish faqat tayyor videolar uchun.", "video.retry": "Qayta transkodlash",
		"upload.st_matched": "Biriktirildi", "upload.no_match": "Shu nomli video topilmadi", "upload.no_lang": "Fayl nomida til kodi yo'q (masalan: dars1.ru.m4a)",
		"upload.sub_lang": "Til kodisiz subtitrlar tili", "upload.sub_lang_hint": "dars1.mp4 yonidagi dars1.srt shu til bilan biriktiriladi.",
		"upload.unknown_lang": "Noma'lum til kodi", "upload.sidecar_sub": "{lang} subtitr", "upload.sidecar_audio": "{lang} audio",
		"upload.attached": "+ {list}", "upload.parent_gone": "Video o'tkazib yuborildi",
		"upload.sidecars":      "Nomi bir xil, oxirida til kodi bo'lsa, video bilan birga ulanadi.",
		"upload.sidecar_title": "Subtitr va audio avtomatik biriktiriladi", "upload.sidecar_example": "dars1.mp4\ndars1.uz.srt\ndars1.ru.srt\ndars1.ru.m4a",
		"video.sections": "Video bo'limlari", "video.tab_overview": "Umumiy", "video.tab_tracks": "Til va subtitrlar", "common.edit": "Tahrirlash",
		"video.tab_embed": "Embed", "video.qualities": "Sifatlar", "video.path": "Joylashuv",
		"links.not_ready": "Test havolalar faqat tayyor videolar uchun.",
		"tracks.audio":    "Audio tillar", "tracks.add_audio": "Audio til qo'shish", "tracks.subtitles": "Subtitrlar", "tracks.add_subtitle": "Subtitr qo'shish",
		"tracks.language": "Til", "tracks.label": "Nomi (pleyerda ko'rinadi)", "tracks.label_auto": "Bo'sh qoldirilsa — tilning o'z nomi",
		"tracks.audio_file": "Audio fayl", "tracks.audio_hint": "M4A, MP3, WAV, FLAC yoki audiosi olinadigan video fayl. Davomiyligi video bilan ±1 soniya mos bo'lishi kerak.",
		"tracks.subtitle_file": "Subtitr fayli", "tracks.subtitle_hint": "SRT yoki WebVTT, 2 MB gacha. UTF-8, Windows-1251 va UTF-16 avtomatik aniqlanadi.",
		"tracks.make_default": "Standart qilish", "tracks.default": "Standart", "tracks.forced": "Majburiy (forced): faqat boshqa tildagi gaplar",
		"tracks.forced_badge": "Forced", "tracks.upload": "Yuklash", "tracks.needs_js": "Audio yuklash uchun JavaScript kerak.",
		"tracks.offset": "Vaqt siljishi (ms)", "tracks.offset_hint": "Musbat — subtitrlar kechroq, manfiy — oldinroq chiqadi. Masalan: 1500 yoki -800.",
		"tracks.offset_short": "siljish", "tracks.cues": "%d ta yozuv", "tracks.waiting": "Video tayyor bo'lgach e'lon qilinadi",
		"tracks.replace": "Almashtirish", "tracks.replace_hint": "Nomi, tili, siljishi va belgilari saqlanadi; faqat matn almashadi.",
		"tracks.audio_delete_confirm": "Bu audio tilni o'chirasizmi? Video qayta transkodlanmaydi.", "tracks.subtitle_delete_confirm": "Bu subtitrni o'chirasizmi?",
		"tracks.no_audio": "Bu videoda audio yo'q.", "tracks.no_subtitles": "Hali subtitr qo'shilmagan.",
		"tracks.no_language": "Til belgilanmagan", "tracks.src_stream": "manba fayldan", "tracks.src_upload": "alohida yuklangan",
		"tracks.st_pending": "fayl kutilmoqda", "tracks.st_uploading": "yuklanmoqda", "tracks.st_processing": "tayyorlanmoqda", "tracks.st_ready": "tayyor", "tracks.st_failed": "xato",
		"tracks.legacy":  "Bu video ko'p tilli audio paydo bo'lishidan oldin tayyorlangan: qo'shimcha audio til qo'shish uchun videoni bir marta qayta transkodlang. Subtitrlar ishlaydi.",
		"tracks.ignored": "Manba fayldagi qo'shilmagan oqimlar", "tracks.ignored_image": "rasmli subtitr (PGS/VobSub) — matnga aylantirib bo'lmaydi; SRT yoki WebVTT faylini yuklang",
		"tracks.ignored_format": "bu subtitr formati qo'llab-quvvatlanmaydi",
		"tracks.no_retranscode": "Til va subtitrlarni o'zgartirish videoni qayta transkodlamaydi — faqat master playlist va o'zgargan trek yangilanadi.",
		"tracks.err_line":       "%d-qatorda xato", "tracks.err_file": "Faylni qabul qilib bo'lmadi", "tracks.err_label": "Nom", "tracks.err_language": "Til",
		"tracks.err_offset_ms": "Vaqt siljishi", "tracks.err_size_bytes": "Fayl hajmi", "tracks.err_too_large": "Fayl tenant uchun ruxsat etilgan hajmdan katta.",
		"tracks.err_duration": "Audio davomiyligi %s, video %s — farq 1 soniyadan oshmasligi kerak.", "tracks.uploading": "Yuklanmoqda… %s%%",
		"tracks.uploaded": "Yuklandi. Audio tayyorlanmoqda — bir necha soniyadan keyin sahifa yangilanadi.",
		"links.title":     "Test havolalar", "links.help": "Har bosishda yangi, qisqa muddatli playback token yaratiladi va havola nusxalanadi. Har bir yaratish audit jurnaliga yoziladi; embed watermarkida sizning emailingiz ko'rinadi.",
		"links.ttl": "Amal qilish muddati", "links.ttl_5m": "5 daqiqa", "links.ttl_1h": "1 soat", "links.ttl_24h": "24 soat",
		"links.copy_embed": "Embed URL nusxalash", "links.copy_hls": "HLS URL nusxalash", "links.copy": "Nusxalash",
		"links.label_embed": "Embed URL", "links.label_hls": "HLS URL (master.m3u8)", "links.working": "Havola yaratilmoqda…",
		"links.copied": "Yangi havola yaratildi va nusxalandi.", "links.generated": "Yangi havola yaratildi.",
		"links.copy_failed": "Havola yaratildi, lekin avtomatik nusxalab bo'lmadi — quyidagi maydondan nusxalang.",
		"links.expires":     "Amal qiladi:", "links.tz": "gacha (Toshkent vaqti)",
		"links.err_rate":      "Juda ko'p havola yaratildi. Birozdan keyin qayta urinib ko'ring.",
		"video.retry_confirm": "Transkodlashni qayta boshlaysizmi?", "video.delete_confirm": "Videoni o'chirasizmi? Webhook yuboriladi, fayllar o'chiriladi.",
		"video.details": "Tafsilotlar", "video.resolution": "O'lcham", "video.source": "Asl fayl", "video.source_gone": "mavjud emas",
		"video.ready_at": "Tayyor bo'lgan", "video.renditions": "Sifatlar (renditions)", "video.bitrate": "Bitreyt",
		"video.jobs": "Transkodlash ishlari va urinishlar", "video.attempt": "Urinish", "video.attempted": "Boshlangan",
		"video.finished": "Tugagan", "video.metadata": "ffprobe ma'lumotlari",

		"upload.error":      "Xato",
		"upload.open_video": "Videoni ochish",

		"webhooks.events": "Hodisalar", "webhooks.pending": "Kutilmoqda", "webhooks.failed": "Xato", "webhooks.disabled": "o'chirilgan",
		"webhooks.help":       "Endpointlarni tenantlar API orqali qo'shadi. Bu yerda yetkazish tarixini ko'rish va qayta yuborish mumkin.",
		"webhooks.deliveries": "Yuborishlar tarixi", "webhooks.event": "Hodisa", "webhooks.attempts": "Urinishlar",
		"webhooks.last": "Oxirgi natija", "webhooks.resend": "Qayta yuborish",
		"webhooks.resend_confirm": "Shu hodisani qayta yuborasizmi? (event ID o'sha — qabul qiluvchi takrorni aniqlay oladi)",

		"audit.admin": "Admin", "audit.action": "Amal", "audit.target": "Obyekt", "audit.details": "Tafsilotlar",

		"account.title": "Hisob", "account.2fa": "Ikki bosqichli tasdiqlash (TOTP)", "account.2fa_on": "Yoqilgan",
		"account.2fa_off": "O'chirilgan", "account.2fa_help": "Google Authenticator, Aegis yoki shunga o'xshash ilova bilan har kirishda kod so'raladi.",
		"account.2fa_enable": "Yoqish", "account.2fa_disable": "O'chirish", "account.2fa_confirm": "Tasdiqlash va yoqish",
		"account.2fa_step1": "Telefonda autentifikator ilovasini oching:", "account.2fa_open_app": "ilovada ochish",
		"account.2fa_step2": "yoki shu kalitni qo'lda kiriting:", "account.2fa_step3": "Ilova ko'rsatgan 6 xonali kodni kiriting.",
		"account.password": "Parolni o'zgartirish", "account.current": "Joriy parol", "account.new": "Yangi parol",
		"account.confirm": "Yangi parolni takrorlang", "account.password_policy": "Kamida 12 belgi. Uzun ibora tavsiya etiladi.",
	},
	"en": { // #nosec G101 -- UI labels, not credentials
		"nav.label": "Main menu", "nav.overview": "Overview", "nav.videos": "Videos", "nav.upload": "Upload",
		"nav.tenants": "Tenants", "nav.apikeys": "API keys", "nav.webhooks": "Webhooks", "nav.audit": "Audit log",
		"nav.account": "Account", "nav.logout": "Log out",
		"common.actions":   "Actions",
		"tenants.subtitle": "Client systems, their limits and embed domains",
		"keys.subtitle":    "Keys tenants use for the API (only a hash is stored)", "audit.subtitle": "Every security-relevant action in the admin panel",
		"users.tenant_hint": "Not used for platform admins.", "nav.users": "Users", "users.subtitle": "People who can sign in to the admin panel and their roles",
		"users.create": "Invite a user", "users.create_help": "The user sets their own password through a single-use link and then enables two-factor authentication. The link is valid for 48 hours.",
		"users.invite_title": "Invite link", "users.invite_help": "Send the link to the user over a secure channel. It works once and is not shown again.",
		"users.invite_expires": "Expires", "users.roles": "Roles", "col.email": "Email", "col.role": "Role", "col.user": "User",
		"col.last_login": "Last sign-in", "col.2fa": "2FA", "common.never": "never", "common.yes": "yes", "common.no": "no",
		"role.platform_admin": "Platform admin", "role.tenant_admin": "Tenant admin", "role.tenant_editor": "Editor", "role.tenant_viewer": "Viewer",
		"role.platform_admin_help": "All tenants, tenant settings and all users.",
		"role.tenant_admin_help":   "Own tenant: videos, upload, folders, API keys, webhooks, users, audit log.",
		"role.tenant_editor_help":  "Own tenant: upload videos, folders, retry and delete.",
		"role.tenant_viewer_help":  "Own tenant: read only (videos and folders).",
		"ustatus.active":           "active", "ustatus.invited": "invited", "ustatus.invite_expired": "invite expired", "ustatus.disabled": "disabled",
		"user.role_change": "Change role", "user.disable": "Disable", "user.enable": "Enable", "user.reset_2fa": "Reset 2FA",
		"user.reinvite": "New invite link", "user.access": "Access", "user.security": "Security",
		"user.disable_confirm":   "Disable this user? All their sessions end.",
		"user.reset_2fa_confirm": "Reset this user's 2FA? They must enable it again at the next sign-in.",
		"user.self_note":         "This is your account: role, disabling and 2FA are not changed here.",
		"user.platform_note":     "The platform admin role cannot be changed. Invite a new user if a tenant user is needed.",
		"user.reset_2fa_help":    "Lost phone: 2FA is removed and the user enables it again at the next sign-in.",
		"invite.title":           "Accept invitation", "invite.help": "Set your own password to sign in to the admin panel. Next you will enable two-factor authentication.",
		"invite.password": "New password", "invite.confirm": "Confirm password", "invite.submit": "Set password",
		"invite.err_invalid":  "This invite link is invalid, already used or expired. Ask your admin for a new one.",
		"invite.err_password": "The password does not meet the policy (12–256 characters) or the confirmation does not match.", "invite.nojs": "This page needs JavaScript.",
		"ok.user_invited": "User created. Copy the invite link and send it to them.", "ok.invite_accepted": "Password set. Now enable two-factor authentication.",
		"err.email_taken": "A user with this email already exists.", "err.last_admin": "This is the last active admin — appoint another admin first.",
		"err.self": "You cannot do this to your own account.", "err.forbidden": "You do not have permission for this page or action.",
		"account.role": "Role", "account.tenant": "Tenant", "account.2fa_required": "Two-factor authentication is mandatory for your account and cannot be turned off.",
		"folders.root": "All videos", "folders.new": "New folder", "folders.name": "Folder name", "folders.rename": "Rename",
		"folders.move": "Move", "folders.move_to": "Destination", "folders.root_option": "— Root (top level) —", "folders.delete": "Delete folder",
		"folders.delete_title": "Delete folder", "folders.delete_empty": "The folder is empty. Delete it?",
		"folders.delete_warn":    "This folder contains %d folders and %d videos. All of them will be deleted (videos and their files too).",
		"folders.delete_confirm": "Yes, delete everything", "folders.cancel": "Cancel", "folders.empty": "This folder is empty.",
		"folders.items": "%d videos · %d folders", "folders.pick_tenant": "Choose a tenant to browse folders.",
		"folders.manage": "Folder actions", "col.folder": "Folder",
		"err.folder_name": "Invalid folder name (1–255 characters, no / or \\).", "err.folder_exists": "A folder with this name already exists here.",
		"err.folder_depth": "Folders are nested too deeply (at most 20 levels).", "err.folder_cycle": "A folder cannot be moved into itself.",
		"upload.drop": "Drop files or a folder here", "upload.drop_help": "The folder structure is kept and video titles come from the file names. Interrupted uploads continue where they stopped.",
		"upload.choose": "Choose files", "upload.choose_folder": "Choose folder", "upload.formats": "MP4, MOV, MKV, WebM, AVI, M4V, MPEG, TS, 3GP, WMV, FLV",
		"upload.open_folder": "Open folder", "upload.dest_now": "Files go to:", "upload.dest_folder": "Folder",
		"upload.destination": "Destination", "upload.folder_hint": "Dropped folders are recreated with the same structure inside this folder.",
		"upload.queue": "Upload queue", "upload.pause_all": "Pause all", "upload.resume_all": "Resume all",
		"upload.retry_failed": "Retry failed", "upload.clear_done": "Clear finished", "upload.overall": "Overall progress",
		"upload.progress": "{pct}% · {sent} / {total}", "upload.eta": "~{eta} left",
		"upload.cancel": "Cancel", "upload.cancel_all": "Cancel all", "upload.cancel_all_confirm": "Cancel {n} uploads? Unfinished videos are deleted.", "upload.other_tab": "This file is being uploaded in another tab — waiting…",
		"upload.st_queued": "queued", "upload.st_creating": "preparing", "upload.st_uploading": "uploading", "upload.st_paused": "paused",
		"upload.st_done": "uploaded", "upload.st_failed": "failed", "upload.st_skipped": "skipped", "upload.st_waiting": "choose the file again",
		"upload.st_duplicate": "duplicate name", "upload.summary": "{done} / {total} uploaded · {skipped} skipped · {failed} failed",
		"upload.waiting_note": "{n} files stopped because the page was reloaded. Choose (or drop) the same files or folder again — they continue where they stopped.",
		"upload.dup_title":    "A video with this name exists", "upload.dup_text": "A video named “{name}” already exists in this folder. What should happen?",
		"upload.dup_all": "Apply to the remaining duplicates", "upload.dup_skip": "Skip", "upload.dup_replace": "Replace", "upload.dup_keep": "Keep both",
		"upload.dup_skipped": "skipped as a duplicate", "upload.already": "already uploaded", "upload.not_video": "not a video file", "upload.retry": "Retry",
		"nav.skip": "Skip to content", "nav.open_menu": "Open menu", "nav.close_menu": "Close menu",
		"nav.collapse": "Collapse sidebar", "nav.sec_content": "Content", "nav.sec_manage": "Management",
		"nav.expand": "Expand sidebar", "nav.collapse_short": "Collapse",
		"theme.label": "Theme", "theme.system": "System", "theme.light": "Light", "theme.dark": "Dark",
		"account.interface": "Interface", "lang.label": "Language",
		"ov.subtitle": "System health at a glance", "videos.subtitle": "Videos across all tenants",
		"videos.none_help": "Change the filters or upload a new video.",
		"login.title":      "Admin sign-in", "login.email": "Email", "login.password": "Password", "login.submit": "Sign in",
		"login.welcome": "Welcome", "login.back": "Back",
		"login.hint":        "After several failed attempts the account is locked for 15 minutes.",
		"login.err_invalid": "Sign-in failed: wrong email or password, or the account is temporarily locked.",
		"login.err_rate":    "Too many attempts. Please try again later.",
		"totp.title":        "Two-factor authentication", "totp.help": "Enter the 6-digit code from your authenticator app.",
		"totp.code": "Code", "totp.submit": "Verify", "totp.err_invalid": "The code is wrong or expired.",

		"err.title": "Error", "err.back": "Back to overview", "err.not_found": "Page or object not found.",
		"err.method": "This action is not allowed here.", "err.internal": "Internal error. Please try again.",
		"err.csrf":            "Request rejected (CSRF check). Reload the page and try again.",
		"err.unauthenticated": "Please sign in first.", "err.invalid": "Invalid input. Please check the fields.",
		"err.source_missing": "The source file was deleted — the video can't be re-transcoded.", "err.state": "Not possible in the video's current state.",
		"err.session_expired": "Your session expired. Please sign in again.", "err.2fa_required": "Enable two-factor authentication to continue.",
		"err.logo":     "Logo not saved (PNG only, ≤ 2 MB, ≤ 2048×2048; check the parameters).",
		"err.password": "Password not changed: wrong current password, new password too short, or confirmation mismatch.",
		"err.totp":     "Wrong code or password.",

		"ok.saved": "Saved.", "ok.created": "Created.", "ok.revoked": "Key revoked.", "ok.deleted": "Deleted.",
		"ok.retried": "Transcoding re-queued.", "ok.resent": "Resend queued.",
		"ok.logo_set": "Logo saved. It applies to newly transcoded videos.", "ok.logo_cleared": "Logo removed.",
		"ok.password": "Password changed. Other sessions were signed out.", "ok.2fa_on": "Two-factor authentication enabled.",
		"ok.2fa_off": "Two-factor authentication disabled.", "ok.logged_out": "You are signed out.",

		"common.none": "Nothing here.", "common.all": "All", "common.create": "Create", "common.save": "Save",
		"common.delete": "Delete", "common.copy": "Copy", "common.filter": "Filter", "common.search": "Search",
		"common.from": "From", "common.to": "To", "common.older": "Older",

		"col.status": "Status", "col.count": "Count", "col.queue": "Queue", "col.state": "State", "col.video": "Video",
		"col.tenant": "Tenant", "col.reason": "Reason", "col.when": "When", "col.name": "Name", "col.domains": "Domains",
		"col.videos": "Videos", "col.storage": "Storage", "col.keys": "Active keys", "col.created": "Created",
		"col.updated": "Updated", "col.title": "Title", "col.duration": "Duration", "col.size": "Size",

		"status.created": "Created", "status.uploading": "Uploading", "status.uploaded": "Uploaded",
		"status.processing": "Processing", "status.ready": "Ready", "status.failed": "Failed",
		"status.partial": "Partial", "status.deleted": "Deleted",
		"wh.pending": "pending", "wh.succeeded": "delivered", "wh.failed": "failed",

		"ov.videos": "Videos", "ov.failures24h": "Failures (24 h)", "ov.queue_waiting": "Jobs waiting",
		"ov.storage": "Storage used", "ov.hls": "HLS", "ov.sources": "sources", "ov.tenants": "Tenants",
		"ov.active_keys": "active API keys", "ov.by_status": "Videos by status", "ov.queue": "Job queue",
		"ov.queue_empty": "The queue is empty.", "ov.recent_failures": "Recent failures (24 h)", "ov.no_failures": "No failures in the last 24 hours.",
		"ov.dashboards": "Grafana dashboards", "ov.grafana_pilot": "Pilot metrics", "ov.grafana_alerts": "Alerts",
		"ov.grafana_logs": "Logs (Loki)",

		"tenant.create": "New tenant", "tenant.domains": "Domains allowed to embed",
		"tenant.domains_hint": "One per line: myrobo.uz or *.myrobo.uz", "tenant.max_upload_gb": "Max size of one file (GB)",
		"tenant.max_duration_min": "Max video duration (minutes)", "tenant.quota_gb": "Total quota (GB)",
		"tenant.settings": "Settings", "tenant.of_quota": "of quota", "tenant.logo": "Burned-in logo",
		"tenant.logo_help": "Optional. The PNG logo is burned into all newly transcoded videos (existing videos are not re-encoded).",
		"tenant.logo_file": "PNG file", "tenant.logo_position": "Position", "tenant.logo_opacity": "Opacity (0–1)",
		"tenant.logo_scale": "Size (fraction of video width)", "tenant.logo_upload": "Upload", "tenant.logo_replace": "Replace",
		"tenant.logo_clear": "Remove logo", "tenant.logo_clear_confirm": "Remove the logo?",

		"keys.created_title": "New API key", "keys.created_help": "Store the key somewhere safe now — it will not be shown again.",
		"keys.prefix": "Prefix", "keys.last_used": "Last used", "keys.revoked": "revoked", "keys.active": "active",
		"keys.revoke": "Revoke", "keys.revoke_confirm": "Revoke this key? Systems using it will stop working.",
		"keys.create":  "Create key",
		"compat.title": "Compatibility API tokens", "compat.help": "UUID-format tokens for customers moving from another video platform (compatibility API). Only a hash is stored; the token is shown once.",
		"compat.created_title": "New compatibility API token", "compat.create": "Create token", "compat.scopes": "Permissions",
		"compat.scope_read": "Read", "compat.scope_write": "Write", "compat.scope_delete": "Delete",
		"compat.settings": "Compatibility API settings", "compat.settings_help": "Affects only the compatibility API; the main API and player are unchanged.",
		"compat.strict_done": "Report \"done\" only when every quality is ready", "compat.strict_done_hint": "When off, a video is \"done\" as soon as its first quality plays (progress below 100).",
		"compat.tokenless": "Token-less pages on the compatibility player", "compat.tokenless_hint": "When on, \"anywhere\" videos play from a direct link and in any page; videos with a domain list play only inside an iframe on those domains — without a signed token. There is no viewer watermark (company name/logo only). Platform administrators only.",
		"compat.stable_hls": "Stable hls_link", "compat.stable_hls_hint": "When on, hls_link is a permanent address that redirects to a freshly signed link on every request. Anyone who has the link can play the video — see ADR 0013.",

		"videos.search_ph": "Title or ID", "videos.include_deleted": "Include deleted", "videos.none": "No videos found.",
		"videos.more_filters": "Filters", "videos.filters_on": "active",
		"video.failure": "Failure reason", "video.preview_help": "Preview through a 15-minute signed link; the watermark is your email.",
		"video.no_preview": "Preview is available for ready videos only.", "video.retry": "Retry transcoding",
		"upload.st_matched": "Matched", "upload.no_match": "No video with this name", "upload.no_lang": "No language code in the name (e.g. lesson1.ru.m4a)",
		"upload.sub_lang": "Language of subtitles without a code", "upload.sub_lang_hint": "lesson1.srt next to lesson1.mp4 is attached in this language.",
		"upload.unknown_lang": "Unknown language code", "upload.sidecar_sub": "{lang} subtitles", "upload.sidecar_audio": "{lang} audio",
		"upload.attached": "+ {list}", "upload.parent_gone": "The video was skipped",
		"upload.sidecars":      "Files with the same name and a language code at the end are attached to the video.",
		"upload.sidecar_title": "Subtitles and audio attach automatically", "upload.sidecar_example": "lesson1.mp4\nlesson1.uz.srt\nlesson1.ru.srt\nlesson1.ru.m4a",
		"video.sections": "Video sections", "video.tab_overview": "Overview", "video.tab_tracks": "Languages & subtitles", "common.edit": "Edit",
		"video.tab_embed": "Embed", "video.qualities": "Qualities", "video.path": "Location",
		"links.not_ready": "Test links are available for ready videos only.",
		"tracks.audio":    "Audio languages", "tracks.add_audio": "Add audio language", "tracks.subtitles": "Subtitles", "tracks.add_subtitle": "Add subtitles",
		"tracks.language": "Language", "tracks.label": "Name (shown in the player)", "tracks.label_auto": "Empty: the language's own name",
		"tracks.audio_file": "Audio file", "tracks.audio_hint": "M4A, MP3, WAV, FLAC or a video file whose audio is used. It must be as long as the video (±1 second).",
		"tracks.subtitle_file": "Subtitle file", "tracks.subtitle_hint": "SRT or WebVTT, up to 2 MB. UTF-8, Windows-1251 and UTF-16 are detected automatically.",
		"tracks.make_default": "Make default", "tracks.default": "Default", "tracks.forced": "Forced: only lines in another language",
		"tracks.forced_badge": "Forced", "tracks.upload": "Upload", "tracks.needs_js": "Uploading audio needs JavaScript.",
		"tracks.offset": "Timing offset (ms)", "tracks.offset_hint": "Positive shows subtitles later, negative earlier. For example 1500 or -800.",
		"tracks.offset_short": "offset", "tracks.cues": "%d cues", "tracks.waiting": "Published when the video is ready",
		"tracks.replace": "Replace", "tracks.replace_hint": "Name, language, offset and flags stay; only the text changes.",
		"tracks.audio_delete_confirm": "Delete this audio language? The video is not re-transcoded.", "tracks.subtitle_delete_confirm": "Delete these subtitles?",
		"tracks.no_audio": "This video has no audio.", "tracks.no_subtitles": "No subtitles yet.",
		"tracks.no_language": "Language not set", "tracks.src_stream": "from the source file", "tracks.src_upload": "uploaded separately",
		"tracks.st_pending": "waiting for the file", "tracks.st_uploading": "uploading", "tracks.st_processing": "processing", "tracks.st_ready": "ready", "tracks.st_failed": "failed",
		"tracks.legacy":  "This video was processed before multi-language audio existed: re-transcode it once to add audio languages. Subtitles work.",
		"tracks.ignored": "Source streams that were not added", "tracks.ignored_image": "image-based subtitles (PGS/VobSub) can't be converted to text; upload an SRT or WebVTT file",
		"tracks.ignored_format": "this subtitle format is not supported",
		"tracks.no_retranscode": "Changing languages and subtitles never re-transcodes the video — only the master playlist and the changed track are rewritten.",
		"tracks.err_line":       "Error on line %d", "tracks.err_file": "The file was not accepted", "tracks.err_label": "Name", "tracks.err_language": "Language",
		"tracks.err_offset_ms": "Timing offset", "tracks.err_size_bytes": "File size", "tracks.err_too_large": "The file is larger than the tenant's limit.",
		"tracks.err_duration": "The audio is %s long and the video %s — they may differ by at most 1 second.", "tracks.uploading": "Uploading… %s%%",
		"tracks.uploaded": "Uploaded. The audio is being prepared — the page refreshes in a few seconds.",
		"links.title":     "Test links", "links.help": "Each click creates a fresh short-lived playback token and copies the link. Every generation is written to the audit log; the embed watermark shows your email.",
		"links.ttl": "Valid for", "links.ttl_5m": "5 minutes", "links.ttl_1h": "1 hour", "links.ttl_24h": "24 hours",
		"links.copy_embed": "Copy embed URL", "links.copy_hls": "Copy HLS URL", "links.copy": "Copy",
		"links.label_embed": "Embed URL", "links.label_hls": "HLS URL (master.m3u8)", "links.working": "Generating link…",
		"links.copied": "New link generated and copied.", "links.generated": "New link generated.",
		"links.copy_failed": "Link generated, but it couldn't be copied automatically — copy it from the field below.",
		"links.expires":     "Valid until", "links.tz": "(Tashkent time)",
		"links.err_rate":      "Too many links generated. Please try again shortly.",
		"video.retry_confirm": "Restart transcoding?", "video.delete_confirm": "Delete this video? A webhook is sent and files are removed.",
		"video.details": "Details", "video.resolution": "Resolution", "video.source": "Source file", "video.source_gone": "not available",
		"video.ready_at": "Ready at", "video.renditions": "Renditions", "video.bitrate": "Bitrate",
		"video.jobs": "Transcode jobs and attempts", "video.attempt": "Attempt", "video.attempted": "Started",
		"video.finished": "Finished", "video.metadata": "ffprobe metadata",

		"upload.error":      "Error",
		"upload.open_video": "Open video",

		"webhooks.events": "Events", "webhooks.pending": "Pending", "webhooks.failed": "Failed", "webhooks.disabled": "disabled",
		"webhooks.help":       "Tenants register endpoints through the API. Here you can inspect delivery history and resend.",
		"webhooks.deliveries": "Delivery history", "webhooks.event": "Event", "webhooks.attempts": "Attempts",
		"webhooks.last": "Last result", "webhooks.resend": "Resend",
		"webhooks.resend_confirm": "Resend this event? (same event ID — the receiver can detect the duplicate)",

		"audit.admin": "Admin", "audit.action": "Action", "audit.target": "Target", "audit.details": "Details",

		"account.title": "Account", "account.2fa": "Two-factor authentication (TOTP)", "account.2fa_on": "Enabled",
		"account.2fa_off": "Disabled", "account.2fa_help": "With Google Authenticator, Aegis or similar, every sign-in asks for a code.",
		"account.2fa_enable": "Enable", "account.2fa_disable": "Disable", "account.2fa_confirm": "Verify and enable",
		"account.2fa_step1": "Open your authenticator app on your phone:", "account.2fa_open_app": "open in app",
		"account.2fa_step2": "or enter this key manually:", "account.2fa_step3": "Enter the 6-digit code the app shows.",
		"account.password": "Change password", "account.current": "Current password", "account.new": "New password",
		"account.confirm": "Repeat new password", "account.password_policy": "At least 12 characters. A long passphrase is recommended.",
	},
}

type langKey struct{}

func langFrom(ctx context.Context) string {
	if l, ok := ctx.Value(langKey{}).(string); ok {
		return l
	}
	return defaultLang
}

func (s *Server) withLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang := defaultLang
		if c, err := r.Cookie(langCookie); err == nil {
			if _, ok := messages[c.Value]; ok {
				lang = c.Value
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), langKey{}, lang)))
	})
}

// setLang stores the UI language preference (not a security-relevant state change).
func (s *Server) setLang(w http.ResponseWriter, r *http.Request) {
	l := r.URL.Query().Get("l")
	if _, ok := messages[l]; ok {
		http.SetCookie(w, &http.Cookie{Name: langCookie, Value: l, Path: "/admin", MaxAge: 365 * 24 * 3600,
			Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	back := "/admin/"
	if ref, err := urlParse(r.Referer()); err == nil && ref.Host == r.Host {
		back = safeNext(ref.RequestURI())
	}
	http.Redirect(w, r, back, http.StatusSeeOther) // #nosec G710 -- safeNext allows only local /admin paths
}

func tr(lang, key string, args ...any) string {
	m := messages[lang]
	v, ok := m[key]
	if !ok {
		v, ok = messages[defaultLang][key]
	}
	if !ok {
		return key
	}
	if len(args) > 0 {
		return fmt.Sprintf(v, args...)
	}
	return v
}

func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func pctOf(a, b int64) float64 {
	if b <= 0 {
		return 0
	}
	return float64(a) * 100 / float64(b)
}

// baseFuncs are placeholders so templates parse; funcsFor binds the language per render.
var baseFuncs = funcsFor(defaultLang)

// displayLoc is the time zone of every time shown in the panel.
var displayLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Tashkent"); err == nil {
		return loc
	}
	return time.UTC
}()

// timeLeft says how much of d is left ("47 soat qoldi", "12 daqiqa qoldi"); "" when nothing is.
func timeLeft(lang string, d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d >= time.Hour:
		return tr(lang, "time.hours_left", int(d/time.Hour))
	default:
		return tr(lang, "time.minutes_left", max(1, int(d/time.Minute)))
	}
}

// localTime formats t the way the panel shows times.
func localTime(t time.Time) string { return t.In(displayLoc).Format("2006-01-02 15:04") }

func funcsFor(lang string) template.FuncMap {
	tsf := localTime
	return template.FuncMap{
		"t":     func(key string, args ...any) string { return tr(lang, key, args...) },
		"bytes": humanBytes,
		"add64": func(a, b int64) int64 { return a + b },
		"bytesp": func(b *int64) string {
			if b == nil {
				return "—"
			}
			return humanBytes(*b)
		},
		"ts":  tsf,
		"i3d": func(slug string, px int) template.HTML { return icon3d(slug, px, false) },
		"ustatus": func(disabled *time.Time, hash *string, inviteExp *time.Time) string {
			return userStatus(disabled != nil, hash != nil, inviteExp, time.Now())
		},
		"i3dl":     func(slug string, px int) template.HTML { return icon3d(slug, px, true) },
		"icon":     icon,
		"initials": initials,
		"tone":     avatarTone,
		"left": func(t *time.Time) string { // "47 soat qoldi" until t, "" once it has passed
			if t == nil {
				return ""
			}
			return timeLeft(lang, time.Until(*t))
		},
		"langname": langpkg.Name,
		"tsp": func(t *time.Time) string {
			if t == nil {
				return "—"
			}
			return tsf(*t)
		},
		"derefs": func(s *string) string {
			if s == nil {
				return ""
			}
			return *s
		},
		"derefi": func(i *int32) int32 {
			if i == nil {
				return 0
			}
			return *i
		},
		"seq": func(n int) []int { // {{range seq 6}}: repeat markup (skeleton placeholders)
			return make([]int, min(max(n, 0), 64))
		},
		"dur": func(f *float64) string {
			if f == nil {
				return "—"
			}
			d := time.Duration(*f * float64(time.Second)).Round(time.Second)
			return fmt.Sprintf("%d:%02d:%02d", int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60)
		},
		"kbps": func(b int32) string { return fmt.Sprintf("%.0f kb/s", float64(b)/1000) },
		"pct":  func(a, b int64) string { return fmt.Sprintf("%.1f%%", pctOf(a, b)) },
		"pctv": func(a, b int64) string { return fmt.Sprintf("%.0f", min(100, pctOf(a, b))) },
		"join": strings.Join,
		"rawjson": func(b []byte) string {
			var v any
			if json.Unmarshal(b, &v) != nil || string(b) == "{}" {
				return ""
			}
			out, _ := json.Marshal(v)
			return string(out)
		},
	}
}

// parsePages parses each page together with the layout.
func parsePages() (map[string]*template.Template, error) {
	pages := map[string]*template.Template{}
	for _, p := range []string{"login", "totp", "error", "overview", "tenants", "tenant", "apikeys", "videos", "video",
		"upload", "webhooks", "webhook", "audit", "account", "users", "user", "invite", "folder_delete"} {
		t, err := template.New(p).Funcs(baseFuncs).ParseFS(adminassets.Templates,
			"templates/layout.html", "templates/sprite.html", "templates/upload_widget.html", "templates/"+p+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", p, err)
		}
		pages[p] = t
	}
	return pages, nil
}

var _ fs.FS = adminassets.Templates

func urlParse(s string) (*url.URL, error) { return url.Parse(s) }
