package kinescopecompat

import (
	"net/http"
	"strconv"
	"strings"
)

// Pagination and ordering (contract §4).

const (
	defaultPerPage = 10
	maxPerPage     = 100
)

type orderItem struct {
	Field string // public field name
	Desc  bool
}

type listQuery struct {
	Page, PerPage int
	Order         []orderItem
}

func (q listQuery) offset() int { return (q.Page - 1) * q.PerPage }

// pageMeta is {"pagination": {...}, "order": {...}}.
type pageMeta struct {
	Pagination struct {
		Page    int `json:"page"`
		PerPage int `json:"per_page"`
		Total   int `json:"total"`
	} `json:"pagination"`
	Order map[string]string `json:"order"`
}

func (q listQuery) meta(total int) pageMeta {
	var m pageMeta
	m.Pagination.Page, m.Pagination.PerPage, m.Pagination.Total = q.Page, q.PerPage, total
	m.Order = map[string]string{}
	for _, o := range q.Order {
		m.Order[o.Field] = map[bool]string{false: "asc", true: "desc"}[o.Desc]
	}
	return m
}

func positiveInt(r *http.Request, name string, def, maxV int) (int, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || (maxV > 0 && n > maxV) {
		msg := name + " must be a positive integer"
		if maxV > 0 {
			msg += " up to " + strconv.Itoa(maxV)
		}
		return 0, errValidation(name, "range", msg)
	}
	return n, nil
}

// parseList reads page, per_page and order. allowed are the sortable public field names;
// def is the order when none is given.
func parseList(r *http.Request, allowed []string, def []orderItem) (listQuery, error) {
	var q listQuery
	var err error
	if q.Page, err = positiveInt(r, "page", 1, 0); err != nil {
		return q, err
	}
	if q.PerPage, err = positiveInt(r, "per_page", defaultPerPage, maxPerPage); err != nil {
		return q, err
	}
	q.Order, err = parseOrder(r.URL.Query().Get("order"), allowed)
	if err != nil {
		return q, err
	}
	if len(q.Order) == 0 {
		q.Order = def
	}
	return q, nil
}

// parseOrder reads "field.dir[,field.dir…]"; dir is "asc" or "desc" (case-sensitive), default asc.
func parseOrder(raw string, allowed []string) ([]orderItem, error) {
	if raw == "" {
		return nil, nil
	}
	var out []orderItem
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		field, dir, hasDir := strings.Cut(strings.TrimSpace(part), ".")
		ok := false
		for _, a := range allowed {
			ok = ok || a == field
		}
		if !ok || seen[field] || (hasDir && dir != "asc" && dir != "desc") {
			return nil, &apiError{Status: http.StatusBadRequest, Code: codeOrderField, Message: "not allowed order field",
				Detail: "allowed: " + strings.Join(allowed, ", ") + " with .asc or .desc"}
		}
		seen[field] = true
		out = append(out, orderItem{Field: field, Desc: dir == "desc"})
	}
	return out, nil
}

// window returns items[offset:offset+perPage] of an in-memory list.
func window[T any](items []T, q listQuery) []T {
	start := min(q.offset(), len(items))
	end := min(start+q.PerPage, len(items))
	return items[start:end]
}
