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
		"nav.design": "Dizayn", "common.actions": "Amallar",
		"login.subtitle": "media-service boshqaruv paneli", "tenants.subtitle": "Mijoz tizimlari, ularning cheklovlari va embed domenlari",
		"keys.subtitle": "Tenantlar API orqali ulanadigan kalitlar (faqat xeshi saqlanadi)", "audit.subtitle": "Admin paneldagi barcha muhim amallar",
		"design.title": "Dizayn variantlari", "design.subtitle": "Bir xil Umumiy ko'rinish va Videolar mazmuni uch xil palitrada, yorug' va qorong'i rejimda.",
		"design.apply": "Butun panelni ko'rish:", "design.placeholder": "Joriy (vaqtinchalik)", "design.light": "Yorug'", "design.dark": "Qorong'i",
		"design.link":   "Havola",
		"design.a_name": "A — Toza neytral", "design.a_desc": "Oq va juda och kulrang fon, to'q slate matn, bitta kuchli indigo urg'u, gradientlarsiz.",
		"design.b_name": "B — Zamonaviy ko'k", "design.b_desc": "Tiniq oq fon, to'q dengiz-ko'k yon panel, yorqin ko'k urg'u; gradient faqat asosiy tugmada.",
		"design.c_name": "C — Premium qorong'i", "design.c_desc": "Har ikkala rejimda qorong'i yon panel, zumrad urg'u, yuqori kontrastli kontent.",
		"nav.skip": "Asosiy qismga o'tish", "nav.open_menu": "Menyuni ochish", "nav.close_menu": "Menyuni yopish",
		"nav.collapse": "Yon panelni yig'ish", "nav.sec_content": "Kontent", "nav.sec_manage": "Boshqaruv",
		"theme.toggle": "Yorug'/qorong'i mavzu", "lang.label": "Til",
		"ov.subtitle": "Tizim holati bir qarashda", "videos.subtitle": "Barcha tenantlarning videolari",
		"videos.none_help": "Filtrlarni o'zgartiring yoki yangi video yuklang.",
		"upload.subtitle":  "Videolar uzilishga chidamli (tus) usulda yuklanadi va avtomatik transkodlanadi.",
		"upload.choose":    "Fayl tanlash", "upload.formats": "MP4, MOV, MKV, WebM, AVI",

		"login.title": "Admin panelga kirish", "login.email": "Email", "login.password": "Parol", "login.submit": "Kirish",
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

		"status.created": "yaratilgan", "status.uploading": "yuklanmoqda", "status.uploaded": "yuklangan",
		"status.processing": "qayta ishlanmoqda", "status.ready": "tayyor", "status.failed": "xato",
		"status.partial": "qisman", "status.deleted": "o'chirilgan",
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
		"keys.create": "Kalit yaratish",

		"videos.search_ph": "Sarlavha yoki ID", "videos.include_deleted": "O'chirilganlarni ham", "videos.none": "Videolar topilmadi.",
		"video.failure": "Xato sababi", "video.preview_help": "15 daqiqalik imzolangan havola orqali ko'rish; watermark — sizning emailingiz.",
		"video.no_preview": "Ko'rish faqat tayyor videolar uchun.", "video.retry": "Qayta transkodlash",
		"video.retry_confirm": "Transkodlashni qayta boshlaysizmi?", "video.delete_confirm": "Videoni o'chirasizmi? Webhook yuboriladi, fayllar o'chiriladi.",
		"video.details": "Tafsilotlar", "video.resolution": "O'lcham", "video.source": "Asl fayl", "video.source_gone": "mavjud emas",
		"video.ready_at": "Tayyor bo'lgan", "video.renditions": "Sifatlar (renditions)", "video.bitrate": "Bitreyt",
		"video.jobs": "Transkodlash ishlari va urinishlar", "video.attempt": "Urinish", "video.attempted": "Boshlangan",
		"video.finished": "Tugagan", "video.metadata": "ffprobe ma'lumotlari",

		"upload.drop": "Video faylni shu yerga tashlang yoki bosib tanlang", "upload.drop_help": "Yuklash uzilib qolsa, xuddi shu faylni qayta tanlang — davom ettiriladi.",
		"upload.title_ph": "Masalan: 1-dars. Kirish", "upload.done": "Yuklandi, qayta ishlanmoqda.", "upload.error": "Xato",
		"upload.resuming": "Davom ettirilmoqda…", "upload.uploading": "Yuklanmoqda…", "upload.open_video": "Videoni ochish",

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
		"nav.design": "Design", "common.actions": "Actions",
		"login.subtitle": "media-service control panel", "tenants.subtitle": "Client systems, their limits and embed domains",
		"keys.subtitle": "Keys tenants use for the API (only a hash is stored)", "audit.subtitle": "Every security-relevant action in the admin panel",
		"design.title": "Design options", "design.subtitle": "The same Overview and Videos content in three palettes, light and dark.",
		"design.apply": "Preview the whole panel:", "design.placeholder": "Current (placeholder)", "design.light": "Light", "design.dark": "Dark",
		"design.link":   "Link",
		"design.a_name": "A — Clean neutral", "design.a_desc": "White and very light gray background, dark slate text, one strong indigo accent, no gradients.",
		"design.b_name": "B — Modern blue", "design.b_desc": "Crisp white background, deep navy sidebar, bright blue accent; the only gradient is on the primary button.",
		"design.c_name": "C — Dark-first premium", "design.c_desc": "Dark sidebar in both themes, emerald accent, high-contrast content area.",
		"nav.skip": "Skip to content", "nav.open_menu": "Open menu", "nav.close_menu": "Close menu",
		"nav.collapse": "Collapse sidebar", "nav.sec_content": "Content", "nav.sec_manage": "Management",
		"theme.toggle": "Light/dark theme", "lang.label": "Language",
		"ov.subtitle": "System health at a glance", "videos.subtitle": "Videos across all tenants",
		"videos.none_help": "Change the filters or upload a new video.",
		"upload.subtitle":  "Videos upload resumably (tus) and are transcoded automatically.",
		"upload.choose":    "Choose file", "upload.formats": "MP4, MOV, MKV, WebM, AVI",

		"login.title": "Admin sign-in", "login.email": "Email", "login.password": "Password", "login.submit": "Sign in",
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

		"status.created": "created", "status.uploading": "uploading", "status.uploaded": "uploaded",
		"status.processing": "processing", "status.ready": "ready", "status.failed": "failed",
		"status.partial": "partial", "status.deleted": "deleted",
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
		"keys.create": "Create key",

		"videos.search_ph": "Title or ID", "videos.include_deleted": "Include deleted", "videos.none": "No videos found.",
		"video.failure": "Failure reason", "video.preview_help": "Preview through a 15-minute signed link; the watermark is your email.",
		"video.no_preview": "Preview is available for ready videos only.", "video.retry": "Retry transcoding",
		"video.retry_confirm": "Restart transcoding?", "video.delete_confirm": "Delete this video? A webhook is sent and files are removed.",
		"video.details": "Details", "video.resolution": "Resolution", "video.source": "Source file", "video.source_gone": "not available",
		"video.ready_at": "Ready at", "video.renditions": "Renditions", "video.bitrate": "Bitrate",
		"video.jobs": "Transcode jobs and attempts", "video.attempt": "Attempt", "video.attempted": "Started",
		"video.finished": "Finished", "video.metadata": "ffprobe metadata",

		"upload.drop": "Drop a video file here or click to choose", "upload.drop_help": "If the upload is interrupted, pick the same file again — it resumes.",
		"upload.title_ph": "e.g. Lesson 1. Introduction", "upload.done": "Uploaded, processing.", "upload.error": "Error",
		"upload.resuming": "Resuming…", "upload.uploading": "Uploading…", "upload.open_video": "Open video",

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

func funcsFor(lang string) template.FuncMap {
	loc, _ := time.LoadLocation("Asia/Tashkent")
	if loc == nil {
		loc = time.UTC
	}
	tsf := func(t time.Time) string { return t.In(loc).Format("2006-01-02 15:04") }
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
		"ts":   tsf,
		"i3d":  func(slug string, px int) template.HTML { return icon3d(slug, px, false) },
		"i3dl": func(slug string, px int) template.HTML { return icon3d(slug, px, true) },
		"icon": icon,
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
		"upload", "webhooks", "webhook", "audit", "account", "design"} {
		t, err := template.New(p).Funcs(baseFuncs).ParseFS(adminassets.Templates,
			"templates/layout.html", "templates/sprite.html", "templates/"+p+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", p, err)
		}
		pages[p] = t
	}
	return pages, nil
}

var _ fs.FS = adminassets.Templates

func urlParse(s string) (*url.URL, error) { return url.Parse(s) }
