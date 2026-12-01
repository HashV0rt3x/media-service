package kinescopecompat

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"media-service/internal/db"
	"media-service/internal/tracks"
	"media-service/internal/transcode"
)

// Subtitles (contract §8) and posters (contract §9).

const maxSubtitleUpload = 10 << 20

func tracksErr(err error) error {
	var ie *tracks.InputError
	switch {
	case errors.As(err, &ie):
		field := ie.Field
		if field == "label" {
			field = "description"
		}
		return errValidation(field, "invalid", ie.Error())
	case errors.Is(err, tracks.ErrNotFound):
		return errNotFound()
	case errors.Is(err, tracks.ErrVideoState):
		return errConflict(err.Error())
	}
	return err
}

func (a *api) loadSubtitle(r *http.Request) (db.Video, db.SubtitleTrack, error) {
	_, v, err := a.loadVideo(r)
	if err != nil {
		return v, db.SubtitleTrack{}, err
	}
	id, err := parseID("subtitle_id", chi.URLParam(r, "subtitle_id"))
	if err != nil {
		return v, db.SubtitleTrack{}, err
	}
	st, err := a.tracks.Subtitle(r.Context(), v, id)
	return v, st, tracksErr(err)
}

func (a *api) subtitleList(r *http.Request, ts []db.SubtitleTrack) ([]subtitleJSON, error) {
	out := make([]subtitleJSON, 0, len(ts))
	for _, t := range ts {
		sv, err := a.subtitleView(r.Context(), t)
		if err != nil {
			return nil, err
		}
		out = append(out, sv)
	}
	return out, nil
}

func (a *api) listSubtitles(w http.ResponseWriter, r *http.Request) {
	_, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	_, subs, err := a.tracks.List(r.Context(), v.ID)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out, err := a.subtitleList(r, subs)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, out)
}

func (a *api) getSubtitle(w http.ResponseWriter, r *http.Request) {
	_, st, err := a.loadSubtitle(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	sv, err := a.subtitleView(r.Context(), st)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, sv)
}

func (a *api) addSubtitle(w http.ResponseWriter, r *http.Request) {
	_, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSubtitleUpload)
	if err := r.ParseMultipartForm(1 << 20); err != nil { // #nosec G120 -- body capped by MaxBytesReader above
		writeErr(w, r, errValidation("file", "required", "send multipart/form-data with language, description and file (up to 10 MB)"))
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	lang := strings.ToLower(strings.TrimSpace(r.FormValue("language")))
	if lang == "" {
		writeErr(w, r, errValidation("language", "required", "language is required (ISO 639-1)"))
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, r, errValidation("file", "required", "file is required (SRT or WebVTT)"))
		return
	}
	data, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil {
		writeErr(w, r, err)
		return
	}
	st, err := a.tracks.AddSubtitle(r.Context(), v, tracks.SubtitleInput{
		Language: lang, Label: strings.TrimSpace(r.FormValue("description")), Data: data,
	})
	if err != nil {
		writeErr(w, r, tracksErr(err))
		return
	}
	sv, err := a.subtitleView(r.Context(), st)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, sv)
}

func (a *api) updateSubtitle(w http.ResponseWriter, r *http.Request) {
	v, st, err := a.loadSubtitle(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		Language    *string `json:"language"`
		Description *string `json:"description"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	p := tracks.SubtitlePatch{Label: in.Description}
	if in.Language != nil {
		l := strings.ToLower(strings.TrimSpace(*in.Language))
		p.Language = &l
	}
	nt, err := a.tracks.UpdateSubtitle(r.Context(), v, st.ID, p)
	if err != nil {
		writeErr(w, r, tracksErr(err))
		return
	}
	sv, err := a.subtitleView(r.Context(), nt)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, sv)
}

func (a *api) reorderSubtitles(w http.ResponseWriter, r *http.Request) {
	_, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var raw []string
	if err := decodeJSON(r, &raw); err != nil {
		writeErr(w, r, err)
		return
	}
	ids := make([]string, 0, len(raw))
	for _, s := range raw {
		id, err := parseID("subtitle_id", s)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		ids = append(ids, id)
	}
	subs, err := a.tracks.ReorderSubtitles(r.Context(), v, ids)
	if err != nil {
		writeErr(w, r, tracksErr(err))
		return
	}
	out, err := a.subtitleList(r, subs)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, out)
}

func (a *api) deleteSubtitle(w http.ResponseWriter, r *http.Request) {
	v, st, err := a.loadSubtitle(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if err := a.tracks.DeleteSubtitle(r.Context(), v, st.ID); err != nil {
		writeErr(w, r, tracksErr(err))
		return
	}
	writeSuccess(w)
}

// ---- posters --------------------------------------------------------------------------------

func (a *api) loadPoster(r *http.Request) (db.Video, db.Poster, error) {
	_, v, err := a.loadVideo(r)
	if err != nil {
		return v, db.Poster{}, err
	}
	id, err := parseID("poster_id", chi.URLParam(r, "poster_id"))
	if err != nil {
		return v, db.Poster{}, err
	}
	p, err := a.q.GetVideoPoster(r.Context(), db.GetVideoPosterParams{ID: id, VideoID: v.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return v, p, errNotFound()
	}
	return v, p, err
}

func (a *api) listPosters(w http.ResponseWriter, r *http.Request) {
	q, err := parseList(r, []string{"created_at"}, []orderItem{{Field: "created_at", Desc: true}})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	_, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	rows, err := a.q.ListVideoPosters(r.Context(), db.ListVideoPostersParams{VideoID: v.ID, OldestFirst: !q.Order[0].Desc, Lim: int32(q.PerPage), Off: int32(q.offset())}) // #nosec G115 -- bounded
	if err != nil {
		writeErr(w, r, err)
		return
	}
	total := 0
	out := make([]posterJSON, 0, len(rows))
	for _, p := range rows {
		total = int(p.Total)
		out = append(out, a.posterView(db.Poster{ID: p.ID, TenantID: p.TenantID, VideoID: p.VideoID, Source: p.Source,
			FromTime: p.FromTime, Status: p.Status, Active: p.Active, StorageKey: p.StorageKey}))
	}
	writeJSON(w, http.StatusOK, map[string]any{"meta": q.meta(total), "data": out})
}

func (a *api) getPoster(w http.ResponseWriter, r *http.Request) {
	_, p, err := a.loadPoster(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, a.posterView(p))
}

// createPosterByTime records a poster and queues the frame grab (status "processing" until done).
func (a *api) createPosterByTime(w http.ResponseWriter, r *http.Request) {
	_, v, err := a.loadVideo(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	var in struct {
		FromTime *float64 `json:"from_time"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, r, err)
		return
	}
	if in.FromTime == nil || *in.FromTime < 0 {
		writeErr(w, r, errValidation("from_time", "required", "from_time (seconds, ≥ 0) is required"))
		return
	}
	if v.DurationSeconds != nil && *in.FromTime >= *v.DurationSeconds {
		writeErr(w, r, errValidation("from_time", "range", "from_time is beyond the video duration"))
		return
	}
	if !playable(v) {
		writeErr(w, r, errConflict("the video is not ready yet"))
		return
	}
	var p db.Poster
	err = pgx.BeginFunc(r.Context(), a.pool, func(tx pgx.Tx) error {
		var err error
		p, err = a.q.WithTx(tx).CreatePoster(r.Context(), db.CreatePosterParams{TenantID: v.TenantID, VideoID: v.ID,
			Source: transcode.PosterSourceFrame, FromTime: *in.FromTime})
		if err != nil {
			return err
		}
		return a.posters.EnqueuePoster(r.Context(), tx, p.ID)
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, a.posterView(p))
}

func (a *api) setActivePoster(w http.ResponseWriter, r *http.Request) {
	v, p, err := a.loadPoster(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if p.Status != "done" {
		writeErr(w, r, errConflict("the poster is not ready ("+p.Status+")"))
		return
	}
	err = pgx.BeginFunc(r.Context(), a.pool, func(tx pgx.Tx) error {
		q := a.q.WithTx(tx)
		if err := q.ClearActivePoster(r.Context(), v.ID); err != nil {
			return err
		}
		p, err = q.ActivatePoster(r.Context(), p.ID)
		return err
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeData(w, a.posterView(p))
}

func (a *api) deletePoster(w http.ResponseWriter, r *http.Request) {
	v, p, err := a.loadPoster(r)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	if _, err := a.q.DeletePoster(r.Context(), db.DeletePosterParams{ID: p.ID, VideoID: v.ID}); err != nil {
		writeErr(w, r, err)
		return
	}
	if p.StorageKey != nil {
		_ = a.store.Delete(r.Context(), *p.StorageKey) // the file is unreachable without its row
	}
	writeSuccess(w)
}
