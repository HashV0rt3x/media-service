package kinescopecompat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/logx"
	"media-service/internal/playlink"
	"media-service/internal/video"
)

// Link refresh on the player host (Phase 18, ADR 0018), like /embed/{id}/refresh and
// /embed/{id}/event on the main host. The player page's HLS links live HLS_LINK_TTL; before one
// expires the page asks for the next. A page opened with ?token= proves itself with that embed
// token; a token-less page (compat_tokenless_embed) with the page token it was given — both name
// one video. Links minted here follow the tenant's origin lock: locked or open, never an app link.

// pageTokenLinks: a token-less page's credential outlives its last refresh by this many link
// lifetimes, so a page whose computer slept can pick up again.
const pageTokenLinks = 3

var errLinkDenied = &apiError{Status: http.StatusForbidden, Code: codeAccessDenied,
	Message: "this video link is invalid or has expired"}

// canonicalVideoID accepts only the canonical id form, the one our pages send.
func canonicalVideoID(raw string) (string, bool) {
	id, err := parseID("video_id", raw)
	return id, err == nil && id == raw
}

// tokenlessAllowed: the privacy under which a page may play without a token (see pageAccess).
func tokenlessAllowed(t db.Tenant, privacy string, domains []string) bool {
	return t.CompatTokenlessEmbed && (privacy == "anywhere" || (privacy == "custom" && len(domains) > 0))
}

// pageEnd is when a token-less page first served at issued stops getting links: LinkTTL after it,
// when its links expired before Phase 18.
func (p *player) pageEnd(issued time.Time) time.Time { return issued.Add(p.linkTTL) }

// signPage issues the credential of a token-less page of v first served at issued.
func (p *player) signPage(v db.Video, issued time.Time) (string, error) {
	ttl := min(pageTokenLinks*p.pageLinks.TTL(), p.pageEnd(issued).Sub(p.now()))
	if ttl < time.Second {
		return "", errLinkDenied
	}
	tok, _, err := p.signer.Sign(auth.KindPage, auth.Claims{VideoID: v.ID, TenantID: v.TenantID,
		IssuedAt: issued.UnixMilli()}, ttl)
	if err != nil {
		return "", fmt.Errorf("sign page token: %w", err)
	}
	return tok, nil
}

func (p *player) refresh(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalVideoID(chi.URLParam(r, "video_id"))
	if !ok {
		writeErr(w, r, errNotFound())
		return
	}
	if ok, wait := p.pageLinks.Allow("compat", p.clientIP(r.Context()), id); !ok {
		retryAfter(w, wait)
		writeErr(w, r, &apiError{Status: http.StatusTooManyRequests, Code: codeRateLimited, Message: "rate limit exceeded"})
		return
	}
	var req playlink.RefreshRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	link, err := p.refreshLink(r.Context(), id, req)
	if err != nil {
		playlink.Counted("compat", false)
		if errors.Is(err, errLinkDenied) {
			logx.From(r.Context()).Info("compat link refresh refused", "video_id", id, "tokenless", req.Token == "")
		}
		writeErr(w, r, err)
		return
	}
	playlink.Counted("compat", true)
	writeJSON(w, http.StatusOK, link)
}

func (p *player) refreshLink(ctx context.Context, id string, req playlink.RefreshRequest) (playlink.Link, error) {
	if req.Token != "" {
		claims, err := p.signer.Verify(auth.KindEmbed, req.Token)
		if err != nil || claims.VideoID != id {
			return playlink.Link{}, errLinkDenied
		}
		v, err := p.videos.GetAny(ctx, id)
		if errors.Is(err, video.ErrNotFound) || (err == nil && (v.TenantID != claims.TenantID || v.DeletedAt != nil)) {
			return playlink.Link{}, errNotFound()
		}
		if err != nil {
			return playlink.Link{}, fmt.Errorf("load video: %w", err)
		}
		if !playable(v) {
			return playlink.Link{}, errConflict("video is not ready for playback")
		}
		t, err := p.q.GetTenant(ctx, v.TenantID)
		if err != nil {
			return playlink.Link{}, fmt.Errorf("load tenant: %w", err)
		}
		return p.pageLinks.Mint(v.ID, t.HlsOriginLock, claims.ExpiresAt()), nil
	}
	claims, err := p.signer.Verify(auth.KindPage, req.Page)
	if err != nil || claims.VideoID != id || claims.IssuedAt == 0 {
		return playlink.Link{}, errLinkDenied
	}
	// The page passed the gate when it was served; the switch and the privacy may have changed
	// since: running pages stop within one link lifetime.
	v, t, privacy, domains, err := p.resolve(ctx, id)
	if err != nil {
		return playlink.Link{}, err
	}
	if v.TenantID != claims.TenantID || !tokenlessAllowed(t, privacy, domains) {
		return playlink.Link{}, errLinkDenied
	}
	if !playable(v) {
		return playlink.Link{}, errConflict("video is not ready for playback")
	}
	issued := claims.IssuedTime()
	page, err := p.signPage(v, issued)
	if err != nil {
		return playlink.Link{}, err
	}
	link := p.pageLinks.Mint(v.ID, t.HlsOriginLock, p.pageEnd(issued))
	link.Page = page
	return link, nil
}

// event records a player's failure report — one log line without tokens, and a metric — e.g.
// native playback refused with the origin lock on. The page's credential may have expired up to
// playlink.EventGrace ago.
func (p *player) event(w http.ResponseWriter, r *http.Request) {
	id, ok := canonicalVideoID(chi.URLParam(r, "video_id"))
	if !ok || !p.pageLinks.AllowEvent(p.clientIP(r.Context())) {
		w.WriteHeader(http.StatusNoContent) // nothing to tell the player either way
		return
	}
	var req playlink.RefreshRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, r, err)
		return
	}
	if !playlink.ValidEvent(req) {
		writeErr(w, r, errValidation("event", "invalid", "unknown event"))
		return
	}
	kind, tok := auth.KindEmbed, req.Token
	if tok == "" {
		kind, tok = auth.KindPage, req.Page
	}
	claims, err := playlink.VerifyRecent(p.signer, kind, tok)
	if err != nil || claims.VideoID != id {
		writeErr(w, r, errLinkDenied)
		return
	}
	t, err := p.q.GetTenant(r.Context(), claims.TenantID)
	if err != nil {
		writeErr(w, r, errNotFound())
		return
	}
	playlink.LogEvent(r.Context(), r, req, id, t.ID, t.HlsOriginLock)
	w.WriteHeader(http.StatusNoContent)
}
