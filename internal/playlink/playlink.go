// Package playlink mints the short-lived HLS links of pages that run our player (embed page,
// compatibility player page, admin previews) and backs their refresh and client event endpoints
// (Phase 18, ADR 0018).
//
// Every link minted here follows the tenant's HLS origin lock: locked with the lock on, open
// otherwise — never an app link. App links are issued only to API keys.
package playlink

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"media-service/internal/auth"
	"media-service/internal/logx"
	"media-service/internal/ratelimit"
)

// Minter mints page links and applies the refresh rate limits. One instance serves every host,
// so the limits count all refresh endpoints together.
type Minter struct {
	links      *auth.SecureLinker
	ttl        time.Duration
	byIP       *ratelimit.Limiter
	byVideo    *ratelimit.Limiter
	now        func() time.Time
	eventsByIP *ratelimit.Limiter
}

// Config of a Minter.
type Config struct {
	Links *auth.SecureLinker
	TTL   time.Duration // HLS_LINK_TTL: lifetime of one link
	// Refresh limits (requests per second, burst): per client IP and per video.
	IPRPS, VideoRPS     float64
	IPBurst, VideoBurst int
	Now                 func() time.Time // nil: time.Now
}

// Defaults of Config (also the defaults of HLS_LINK_TTL and HLS_REFRESH_*_RATE_LIMIT_*). A viewer
// refreshes about every 8 minutes: the limits leave room for a school behind one address and a
// thousand viewers of one video.
const (
	DefaultTTL        = 10 * time.Minute
	DefaultIPRPS      = 5.0
	DefaultIPBurst    = 100
	DefaultVideoRPS   = 20.0
	DefaultVideoBurst = 600
)

// New returns a Minter; zero fields of c take the defaults.
func New(c Config) *Minter {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.TTL <= 0 {
		c.TTL = DefaultTTL
	}
	if c.IPRPS <= 0 || c.IPBurst < 1 {
		c.IPRPS, c.IPBurst = DefaultIPRPS, DefaultIPBurst
	}
	if c.VideoRPS <= 0 || c.VideoBurst < 1 {
		c.VideoRPS, c.VideoBurst = DefaultVideoRPS, DefaultVideoBurst
	}
	return &Minter{links: c.Links, ttl: c.TTL, now: c.Now,
		byIP: ratelimit.New(c.IPRPS, c.IPBurst), byVideo: ratelimit.New(c.VideoRPS, c.VideoBurst),
		eventsByIP: ratelimit.New(1, 30)}
}

// TTL is the lifetime of one link.
func (m *Minter) TTL() time.Duration { return m.ttl }

// Now is the Minter's clock.
func (m *Minter) Now() time.Time { return m.now() }

// Link is a freshly minted page link, also the JSON answer of the refresh endpoints.
type Link struct {
	// Prefix is "/hls/<token>/<expires>/[l/]<videoID>": the player puts it in front of the file
	// names (master.m3u8, poster.jpg, …) and swaps it into the URLs it already has.
	Prefix string `json:"prefix"`
	// ExpiresIn is the link's remaining lifetime in seconds: the player refreshes before then.
	ExpiresIn int `json:"expires_in"`
	// Page is the renewed page token of a token-less compatibility player page.
	Page    string    `json:"page,omitempty"`
	Expires time.Time `json:"-"`
}

// Mint returns the link of videoID for a page of a tenant with the given origin lock: valid for
// TTL, but never past notAfter (the page's own token; zero = no limit).
func (m *Minter) Mint(videoID string, originLock bool, notAfter time.Time) Link {
	now := m.now()
	exp := now.Add(m.ttl)
	if !notAfter.IsZero() && notAfter.Before(exp) {
		exp = notAfter
	}
	exp = time.Unix(exp.Unix(), 0) // whole seconds, like the link
	return Link{Prefix: m.links.PrefixFor(videoID, exp, auth.PageLinkMode(originLock)),
		ExpiresIn: max(0, int(exp.Sub(now)/time.Second)), Expires: exp}
}

var refreshes = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "hls_link_refresh_total",
	Help: "Refresh requests of player pages' HLS links by endpoint (embed, compat, admin) and result (ok, refused, rate_limited).",
}, []string{"endpoint", "result"})

var playerEvents = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "player_events_total",
	Help: "Playback failures reported by the player (event, engine hls.js|native, origin_lock true|false).",
}, []string{"event", "engine", "origin_lock"})

func init() {
	prometheus.MustRegister(refreshes, playerEvents)
	for _, ep := range []string{"embed", "compat", "admin"} {
		for _, res := range []string{"ok", "refused", "rate_limited"} {
			refreshes.WithLabelValues(ep, res)
		}
	}
}

// Allow applies the refresh limits for a request from ip for videoID. When it returns false the
// caller answers 429 with Retry-After = wait.
func (m *Minter) Allow(endpoint, ip, videoID string) (bool, time.Duration) {
	if ok, wait := m.byIP.Allow("ip:" + ip); !ok {
		refreshes.WithLabelValues(endpoint, "rate_limited").Inc()
		return false, wait
	}
	if ok, wait := m.byVideo.Allow("video:" + videoID); !ok {
		refreshes.WithLabelValues(endpoint, "rate_limited").Inc()
		return false, wait
	}
	return true, 0
}

// Counted records the result of a refresh request that passed the limits: ok or refused.
func Counted(endpoint string, ok bool) {
	res := "refused"
	if ok {
		res = "ok"
	}
	refreshes.WithLabelValues(endpoint, res).Inc()
}

// RefreshRequest is the body of a refresh or event request: the credential of the page.
type RefreshRequest struct {
	Token string `json:"token,omitempty"` // embed token (embed page, compat page opened with ?token=)
	Page  string `json:"page,omitempty"`  // page token (token-less compat page)
	// Event fields (event endpoint only).
	Event  string `json:"event,omitempty"`
	Engine string `json:"engine,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Events the player reports (one each per page view at most, see web/embed/player.js).
var events = map[string]bool{
	"playback_refused": true, // a media request was refused (403) again after a refresh
	"refresh_failed":   true, // the page could not get a fresh link
}

var engines = map[string]bool{"hls.js": true, "native": true}

var detailRe = regexp.MustCompile(`^[A-Za-z0-9 _.:/-]{0,64}$`)

// EventGrace: a failure report may come a while after the page's credential expired (a page
// left open, a laptop that slept).
const EventGrace = time.Hour

// VerifyRecent verifies tok like s.Verify but also accepts a token that expired less than
// EventGrace ago: only for event reports, never for links.
func VerifyRecent(s *auth.Signer, kind, tok string) (auth.Claims, error) {
	c, err := s.Verify(kind, tok)
	if err == nil {
		return c, nil
	}
	return s.WithClock(func() time.Time { return time.Now().Add(-EventGrace) }).Verify(kind, tok)
}

// ValidEvent reports whether the event fields of req are well-formed.
func ValidEvent(req RefreshRequest) bool {
	return events[req.Event] && engines[req.Engine] && detailRe.MatchString(req.Detail)
}

// AllowEvent limits event reports per client IP (a page sends at most a few).
func (m *Minter) AllowEvent(ip string) bool {
	ok, _ := m.eventsByIP.Allow("ip:" + ip)
	return ok
}

// LogEvent writes a player's report as one log line (no tokens) and counts it, so a client that
// cannot play — e.g. an iPhone with the origin lock on — shows up before customers report it.
func LogEvent(ctx context.Context, r *http.Request, req RefreshRequest, videoID, tenantID string, originLock bool) {
	lock := "false"
	if originLock {
		lock = "true"
	}
	playerEvents.WithLabelValues(req.Event, req.Engine, lock).Inc()
	ua := r.UserAgent()
	if len(ua) > 256 {
		ua = ua[:256]
	}
	logx.From(ctx).Warn("player event", "event", req.Event, "engine", req.Engine, "detail", req.Detail,
		"video_id", videoID, "tenant_id", tenantID, "origin_lock", originLock, "user_agent", strings.ToValidUTF8(ua, "?"))
}
