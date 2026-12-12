package admin

// UI strings of Phase 18 (HLS link hardening), merged into messages at start-up.
var messagesPhase18 = map[string]map[string]string{ // #nosec G101 -- UI labels, not credentials
	"uz": { // #nosec G101 -- UI labels, not credentials
		"hlslock.title": "HLS havolalarini himoyalash",
		"hlslock.help": "Yoqilsa, pleyer sahifalari (embed, moslik pleyeri, admin ko'rish) oladigan HLS havolalari faqat shu sahifadagi " +
			"pleyerda ishlaydi: havolani brauzerda alohida ochish yoki boshqa saytda ishlatish 403 beradi. Mobil ilova, Smart TV va " +
			"boshqa o'z pleyerlari uchun mijoz API kaliti bilan kind: \"app\" havolasini oladi. Bu havolani oddiy ulashishni to'xtatadi, " +
			"qat'iy yuklab oluvchini emas — buning uchun DRM kerak.",
		"hlslock.on": "HLS havolalarini faqat o'z pleyerimizga bog'lash (origin lock)",
		"hlslock.hint": "Moslik API (Kinescope) javoblaridagi havolalar, jumladan doimiy hls_link, bu sozlamaga bog'liq emas. " +
			"Faqat platforma administratori o'zgartiradi; har bir o'zgarish auditga yoziladi.",
		"links.label_hls_app": "HLS ilova havolasi (master.m3u8): VLC yoki ilovada ochiladi, brauzer tabida 403 (origin lock yoqilgan)",
		"hlslock.iphone": "Diqqat: iPhone'dagi Safari'ning o'z pleyeri (iOS 17.0 va eskilari, ba'zi ilova ichidagi brauzerlar) " +
			"kerakli sarlavhalarni yubormasligi mumkin. Haqiqiy iPhone'da tekshirilmaguncha ishlab chiqarishda yoqmang.",
	},
	"en": { // #nosec G101 -- UI labels, not credentials
		"hlslock.title": "HLS link protection",
		"hlslock.help": "When on, the HLS links our player pages get (embed, compatibility player, admin previews) work only in the " +
			"player on that page: opening a link in a browser tab or using it on another site gets 403. For a mobile app, a smart TV " +
			"or another player of their own, the customer asks for a link of kind \"app\" with their API key. This stops casual link " +
			"sharing, not a determined downloader — that needs DRM.",
		"hlslock.on": "Lock HLS links to our player (origin lock)",
		"hlslock.hint": "Links in compatibility API (Kinescope) responses, including the stable hls_link, are not affected. " +
			"Platform administrators only; every change is audited.",
		"links.label_hls_app": "HLS app link (master.m3u8): opens in VLC or an app; a browser tab gets 403 (origin lock is on)",
		"hlslock.iphone": "Caution: Safari's own player on iPhone (iOS 17.0 and older, some in-app browsers) may not send the " +
			"headers this needs. Do not turn it on in production until it has been checked on a real iPhone.",
	},
}

func init() {
	for lang, m := range messagesPhase18 {
		for k, v := range m {
			messages[lang][k] = v
		}
	}
}
