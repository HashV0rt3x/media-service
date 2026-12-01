package kinescopecompat

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
	"media-service/internal/webhook"
)

// Privacy domains (contract §10) and webhooks (contract §13).

type privacyDomainJSON struct {
	ID                string  `json:"id"`
	WorkspaceID       string  `json:"workspace_id"`
	Domain            string  `json:"domain"`
	CreatedByUserName string  `json:"created_by_user_name"`
	CreatedAt         string  `json:"created_at"`
	UpdatedAt         *string `json:"updated_at"`
	ArchivedAt        *string `json:"archived_at"`
	MediaCount        int64   `json:"media_count"`
}

func privacyDomainView(p db.GetPrivacyDomainRow) privacyDomainJSON {
	return privacyDomainJSON{ID: p.ID, WorkspaceID: p.TenantID, Domain: p.Domain, CreatedByUserName: p.CreatedBy,
		CreatedAt: ts(p.CreatedAt), UpdatedAt: tsp(p.UpdatedAt), ArchivedAt: tsp(p.ArchivedAt), MediaCount: p.MediaCount}
}

func (a *api) listPrivacyDomains(w http.ResponseWriter, r *http.Request) {
	off, err := positiveInt(r, "offset", 0, 0)
	if r.URL.Query().Get("offset") == "0" {
		off, err = 0, nil
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	limit, err := positiveInt(r, "limit", defaultPerPage, maxPerPage)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if _, err := parseOrder(r.URL.Query().Get("order"), []string{"created_at"}); err != nil {
		writeErr(w, r, err)
		return
	}
	p := principal(r)
	rows, err := a.q.ListPrivacyDomains(r.Context(), db.ListPrivacyDomainsParams{TenantID: p.TenantID, Lim: int32(limit), Off: int32(off)}) // #nosec G115 -- bounded
	if err != nil {
		writeErr(w, r, err)
		return
	}
	total := 0
	out := make([]privacyDomainJSON, 0, len(rows))
	for _, x := range rows {
		total = int(x.Total)
		out = append(out, privacyDomainView(db.GetPrivacyDomainRow{ID: x.ID, TenantID: x.TenantID, Domain: x.Domain,
			CreatedBy: x.CreatedBy, CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, ArchivedAt: x.ArchivedAt, MediaCount: x.MediaCount}))
	}
	if len(rows) == 0 && off > 0 { // past the end: still report the total
		all, err := a.q.ListPrivacyDomains(r.Context(), db.ListPrivacyDomainsParams{TenantID: p.TenantID, Lim: 1, Off: 0})
		if err == nil && len(all) > 0 {
			total = int(all[0].Total)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"meta": map[string]any{"offset": off, "limit": limit, "total": total,
		"total_count": total, "order": map[string]string{"created_at": "asc"}, "parent_id": nil}, "data": out})
}

// changeDomains rewrites the tenant's allowed_domains (the list the embed CSP reads) under a row
// lock; a trigger keeps privacy_domains in step (migration 00009).
func (a *api) changeDomains(r *http.Request, fn func(q *db.Queries, cur []string) ([]string, error)) error {
	return pgx.BeginFunc(r.Context(), a.pool, func(tx pgx.Tx) error {
		q := a.q.WithTx(tx)
		t, err := q.GetTenantForUpdate(r.Context(), principal(r).TenantID)
		if err != nil {
			return err
		}
		next, err := fn(q, slices.Clone(t.AllowedDomains))
		if err != nil {
			return err
		}
		_, err = q.UpdateTenantDomains(r.Context(), db.UpdateTenantDomainsParams{ID: t.ID, AllowedDomains: next})
		return err
	})
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, s) })
}

func (a *api) createPrivacyDomain(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Domain *string `json:"domain"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.Domain == nil {
		writeErr(w, r, errValidation("domain", "required", "domain is required"))
		return
	}
	ds, err := cleanDomains("domain", []string{*in.Domain})
	if err != nil || len(ds) != 1 {
		writeErr(w, r, errValidation("domain", "hostname", "domain must be a host name such as example.com or *.example.com"))
		return
	}
	d := ds[0]
	err = a.changeDomains(r, func(q *db.Queries, cur []string) ([]string, error) {
		if containsFold(cur, d) {
			return nil, errValidation("domain", "exists", "this domain is already in the list")
		}
		return append(cur, d), nil
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	p := principal(r)
	_ = a.q.SetPrivacyDomainCreatedBy(r.Context(), db.SetPrivacyDomainCreatedByParams{TenantID: p.TenantID, Domain: d,
		CreatedBy: "api token " + p.TokenID})
	a.writePrivacyDomainByName(w, r, d)
}

func (a *api) writePrivacyDomainByName(w http.ResponseWriter, r *http.Request, d string) {
	p := principal(r)
	rows, err := a.q.ListPrivacyDomains(r.Context(), db.ListPrivacyDomainsParams{TenantID: p.TenantID, Lim: 10000, Off: 0})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	for _, x := range rows {
		if strings.EqualFold(x.Domain, d) {
			a.writePrivacyDomain(w, r, x.ID)
			return
		}
	}
	writeErr(w, r, errNotFound())
}

func (a *api) writePrivacyDomain(w http.ResponseWriter, r *http.Request, id string) {
	row, err := a.q.GetPrivacyDomain(r.Context(), db.GetPrivacyDomainParams{ID: id, TenantID: principal(r).TenantID})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, privacyDomainView(row))
}

func (a *api) loadPrivacyDomain(r *http.Request) (db.GetPrivacyDomainRow, error) {
	id, err := parseID("domain_id", chi.URLParam(r, "domain_id"))
	if err != nil {
		return db.GetPrivacyDomainRow{}, err
	}
	row, err := a.q.GetPrivacyDomain(r.Context(), db.GetPrivacyDomainParams{ID: id, TenantID: principal(r).TenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound()
	}
	return row, err
}

func (a *api) updatePrivacyDomain(w http.ResponseWriter, r *http.Request) {
	row, err := a.loadPrivacyDomain(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Domain   *string `json:"domain"`
		Archived *bool   `json:"archived"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	name := row.Domain
	if in.Domain != nil {
		ds, err := cleanDomains("domain", []string{*in.Domain})
		if err != nil || len(ds) != 1 {
			writeErr(w, r, errValidation("domain", "hostname", "domain must be a host name such as example.com or *.example.com"))
			return
		}
		name = ds[0]
	}
	archived := row.ArchivedAt != nil
	if in.Archived != nil {
		archived = *in.Archived
	}
	err = a.changeDomains(r, func(q *db.Queries, cur []string) ([]string, error) {
		if !strings.EqualFold(name, row.Domain) {
			if containsFold(cur, name) {
				return nil, errValidation("domain", "exists", "this domain is already in the list")
			}
			// rename the row first so it keeps its id when the list changes below
			if err := q.RenamePrivacyDomain(r.Context(), db.RenamePrivacyDomainParams{ID: row.ID, TenantID: row.TenantID, Domain: name}); err != nil {
				if strings.Contains(err.Error(), "privacy_domains_uniq") {
					return nil, errValidation("domain", "exists", "this domain is already in the list")
				}
				return nil, err
			}
		}
		next := slices.DeleteFunc(cur, func(x string) bool { return strings.EqualFold(x, row.Domain) || strings.EqualFold(x, name) })
		if !archived {
			next = append(next, name)
		}
		return next, nil
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	a.writePrivacyDomain(w, r, row.ID)
}

func (a *api) deletePrivacyDomain(w http.ResponseWriter, r *http.Request) {
	row, err := a.loadPrivacyDomain(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	err = a.changeDomains(r, func(q *db.Queries, cur []string) ([]string, error) {
		next := slices.DeleteFunc(cur, func(x string) bool { return strings.EqualFold(x, row.Domain) })
		if err := q.DeletePrivacyDomainRow(r.Context(), db.DeletePrivacyDomainRowParams{ID: row.ID, TenantID: row.TenantID}); err != nil {
			return nil, err
		}
		return next, nil
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeSuccess(w)
}

// ---- webhooks -------------------------------------------------------------------------------

const redacted = "<REDACTED>"

type webhookJSON struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Endpoint  string   `json:"endpoint"`
	Login     string   `json:"login"`
	Password  string   `json:"password"`
	Events    []string `json:"events"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt *string  `json:"updated_at"`
	DeletedAt *string  `json:"deleted_at"`
	Secret    string   `json:"secret,omitempty"` // ours: shown once, on create
}

// webhookView never includes the Basic-auth password (contract §13).
func webhookView(e db.WebhookEndpoint) webhookJSON {
	pw := ""
	if e.BasicPasswordEnc != nil {
		pw = redacted
	}
	return webhookJSON{ID: e.ID, Name: e.Name, Endpoint: e.Url, Login: e.BasicLogin, Password: pw, Events: nonNil(e.Events),
		CreatedAt: ts(e.CreatedAt), UpdatedAt: tsp(&e.UpdatedAt)}
}

// kinescopeEvents are the 13 documented event names; only media.update.status is in scope.
var kinescopeEvents = []string{webhook.CompatStatusEvent, "live.created", "live.connected", "live.disconnected",
	"live.finished", "live.cancelled", "live.enabled", "speak.call.started", "speak.call.finished",
	"speak.participant.joined", "speak.participant.left", "speak.record.started", "speak.record.finished"}

type webhookWrite struct {
	Name     *string   `json:"name"`
	Endpoint *string   `json:"endpoint"`
	Login    *string   `json:"login"`
	Password *string   `json:"password"`
	Events   *[]string `json:"events"`
}

// validate checks a create (all required fields) or an update (present fields only) and returns
// the endpoint URL, events, name and login to store; password is handled by the caller.
func (a *api) validateWebhook(in webhookWrite, cur *db.WebhookEndpoint) (url string, events []string, name, login string, err error) {
	if cur != nil {
		url, events, name, login = cur.Url, cur.Events, cur.Name, cur.BasicLogin
	}
	if in.Endpoint != nil {
		u, verr := webhook.ValidateURL(*in.Endpoint, a.allowPriv)
		if verr != nil {
			return "", nil, "", "", errValidation("endpoint", "url", verr.Error())
		}
		url = u.String()
	} else if cur == nil {
		return "", nil, "", "", errValidation("endpoint", "required", "endpoint is required")
	}
	if in.Events != nil {
		events = nil
		for i, e := range *in.Events {
			if !slices.Contains(kinescopeEvents, e) {
				return "", nil, "", "", &apiError{Status: http.StatusBadRequest, Code: codeValidation, Message: "validation error",
					Invalid: []invalidParam{{Index: i, Name: "events", Reason: "oneof", Message: "unknown event " + strconv.Quote(e)}}}
			}
			if e != webhook.CompatStatusEvent {
				return "", nil, "", "", &apiError{Status: http.StatusBadRequest, Code: codeValidation, Message: "validation error",
					Invalid: []invalidParam{{Index: i, Name: "events", Reason: "oneof", Message: e + " is not supported (live and Speak are out of scope); use media.update.status"}}}
			}
			if !slices.Contains(events, e) {
				events = append(events, e)
			}
		}
	}
	if len(events) == 0 {
		return "", nil, "", "", errValidation("events", "required", "at least one event (media.update.status) is required")
	}
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
		if len(name) > 255 {
			return "", nil, "", "", errValidation("name", "max", "name is longer than 255 characters")
		}
	}
	if in.Login != nil {
		login = *in.Login
		if len(login) > 255 || strings.ContainsAny(login, ":\r\n\x00") {
			return "", nil, "", "", errValidation("login", "invalid", "login must be up to 255 characters without ':' or control characters")
		}
	}
	if in.Password != nil && (len(*in.Password) > 1024 || strings.ContainsAny(*in.Password, "\r\n\x00")) {
		return "", nil, "", "", errValidation("password", "invalid", "password must be up to 1024 characters without control characters")
	}
	return url, events, name, login, nil
}

// sealPassword returns the sealed Basic-auth password (nil = none).
func (a *api) sealPassword(tenantID string, pw *string, cur []byte) ([]byte, error) {
	if pw == nil {
		return cur, nil
	}
	if *pw == "" {
		return nil, nil
	}
	return a.sealer.SealBasicPassword(*pw, tenantID)
}

func (a *api) createWebhook(w http.ResponseWriter, r *http.Request) {
	var in webhookWrite
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	url, events, name, login, err := a.validateWebhook(in, nil)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	p := principal(r)
	secret, err := webhook.NewSecret()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	secEnc, err := a.sealer.Seal(secret, p.TenantID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	pwEnc, err := a.sealPassword(p.TenantID, in.Password, nil)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	e, err := a.q.CreateCompatWebhook(r.Context(), db.CreateCompatWebhookParams{TenantID: p.TenantID, Url: url, SecretEnc: secEnc,
		Events: events, Name: name, BasicLogin: login, BasicPasswordEnc: pwEnc})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	v := webhookView(e)
	v.Secret = secret
	writeData(w, v)
}

func (a *api) loadWebhook(r *http.Request) (db.WebhookEndpoint, error) {
	id, err := parseID("webhook_id", chi.URLParam(r, "webhook_id"))
	if err != nil {
		return db.WebhookEndpoint{}, err
	}
	e, err := a.q.GetCompatWebhook(r.Context(), db.GetCompatWebhookParams{ID: id, TenantID: principal(r).TenantID})
	if errors.Is(err, pgx.ErrNoRows) {
		return e, errNotFound()
	}
	return e, err
}

func (a *api) listWebhooks(w http.ResponseWriter, r *http.Request) {
	q, err := parseList(r, []string{"name"}, []orderItem{{Field: "name"}})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	rows, err := a.q.ListCompatWebhooks(r.Context(), db.ListCompatWebhooksParams{TenantID: principal(r).TenantID,
		Lim: int32(q.PerPage), Off: int32(q.offset())}) // #nosec G115 -- bounded
	if err != nil {
		writeErr(w, r, err)
		return
	}
	total := 0
	out := make([]webhookJSON, 0, len(rows))
	for _, x := range rows {
		total = int(x.Total)
		out = append(out, webhookView(db.WebhookEndpoint{ID: x.ID, TenantID: x.TenantID, Url: x.Url, Events: x.Events,
			CreatedAt: x.CreatedAt, UpdatedAt: x.UpdatedAt, Name: x.Name, BasicLogin: x.BasicLogin, BasicPasswordEnc: x.BasicPasswordEnc}))
	}
	if q.Order[0].Desc {
		slices.Reverse(out)
	}
	writeJSON(w, http.StatusOK, map[string]any{"meta": q.meta(total), "data": out})
}

func (a *api) updateWebhook(w http.ResponseWriter, r *http.Request) {
	cur, err := a.loadWebhook(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in webhookWrite
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	url, events, name, login, err := a.validateWebhook(in, &cur)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	pwEnc, err := a.sealPassword(cur.TenantID, in.Password, cur.BasicPasswordEnc)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	e, err := a.q.UpdateCompatWebhook(r.Context(), db.UpdateCompatWebhookParams{ID: cur.ID, TenantID: cur.TenantID, Url: url,
		Events: events, Name: name, BasicLogin: login, BasicPasswordEnc: pwEnc})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, webhookView(e))
}

func (a *api) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	e, err := a.loadWebhook(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if _, err := a.q.DeleteCompatWebhook(r.Context(), db.DeleteCompatWebhookParams{ID: e.ID, TenantID: e.TenantID}); err != nil {
		writeErr(w, r, err)
		return
	}
	writeSuccess(w)
}
