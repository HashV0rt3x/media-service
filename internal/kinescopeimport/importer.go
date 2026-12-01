package kinescopeimport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/db"
	"media-service/internal/fetch"
	"media-service/internal/folder"
	"media-service/internal/storage"
	"media-service/internal/tenant"
	"media-service/internal/tracks"
	"media-service/internal/video"
)

const source = "kinescope"

// ErrCollision stops an import before anything is written: an id or alias of the source is
// already used by something that this import did not create.
var ErrCollision = errors.New("id collision: nothing was imported")

// Options of one run.
type Options struct {
	TenantID string
	Apply    bool     // false = dry run (the default): read only, report what would happen
	Projects []string // limit to these project ids (all when empty)
	MaxBytes int64    // per source file (the tenant's limit applies too)
}

// Item is the outcome for one source object.
type Item struct {
	Kind     string `json:"kind"`
	SourceID string `json:"snapshotid"`
	Title    string `json:"title,omitempty"`
	Status   string `json:"status"` // would_import, imported, skipped, failed, not_downloadable
	Reason   string `json:"reason,omitempty"`
}

// Collision is an id that is already taken.
type Collision struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// Report summarises a run (printed and saved as JSON).
type Report struct {
	RunID      string         `json:"run_id,omitempty"`
	TenantID   string         `json:"tenant_id"`
	DryRun     bool           `json:"dry_run"`
	StartedAt  time.Time      `json:"started_at"`
	FinishedAt time.Time      `json:"finished_at"`
	Counts     map[string]int `json:"counts"`
	Items      []Item         `json:"items"`
	Collisions []Collision    `json:"collisions,omitempty"`
	// NotDownloadable lists videos whose source file the API did not offer (no download_link).
	NotDownloadable []Item `json:"not_downloadable,omitempty"`
}

func (r *Report) add(it Item) {
	r.Items = append(r.Items, it)
	r.Counts[it.Status]++
	if it.Status == "not_downloadable" {
		r.NotDownloadable = append(r.NotDownloadable, it)
	}
}

// Importer writes through our services, like any other upload.
type Importer struct {
	Pool     *pgxpool.Pool
	Videos   *video.Service
	Tracks   *tracks.Service
	Store    storage.Storage
	Fetch    *fetch.Fetcher
	Client   *Client
	Progress io.Writer // optional progress lines
}

func (im *Importer) progress(format string, a ...any) {
	if im.Progress != nil {
		_, _ = fmt.Fprintf(im.Progress, format+"\n", a...)
	}
}

type snapshot struct {
	projects []Project
	folders  []Folder // parents before children
	videos   []Video
}

// Run reads the source, checks every id, and (with Apply) imports what is not imported yet.
func (im *Importer) Run(ctx context.Context, o Options) (Report, error) {
	rep := Report{TenantID: o.TenantID, DryRun: !o.Apply, StartedAt: time.Now().UTC(), Counts: map[string]int{}}
	q := db.New(im.Pool)
	t, err := q.GetTenant(ctx, o.TenantID)
	if err != nil {
		return rep, fmt.Errorf("tenant %s: %w", o.TenantID, err)
	}
	src, err := im.read(ctx, o)
	if err != nil {
		return rep, err
	}
	im.progress("source: %d projects, %d folders, %d videos", len(src.projects), len(src.folders), len(src.videos))
	if rep.Collisions, err = im.collisions(ctx, q, t.ID, src); err != nil {
		return rep, err
	}
	if len(rep.Collisions) > 0 {
		rep.FinishedAt = time.Now().UTC()
		return rep, ErrCollision
	}
	if !o.Apply {
		im.plan(ctx, q, t.ID, src, &rep)
		rep.FinishedAt = time.Now().UTC()
		return rep, nil
	}
	run, err := q.CreateImportRun(ctx, db.CreateImportRunParams{TenantID: t.ID, Source: source, DryRun: false})
	if err != nil {
		return rep, err
	}
	rep.RunID = run.ID
	maxBytes := t.MaxUploadBytes
	if o.MaxBytes > 0 {
		maxBytes = min(maxBytes, o.MaxBytes)
	}
	for _, p := range src.projects {
		rep.add(im.project(ctx, q, t.ID, p))
	}
	for _, f := range src.folders {
		rep.add(im.folder(ctx, q, t.ID, f))
	}
	for i, v := range src.videos {
		it := im.video(ctx, q, t.ID, v, maxBytes)
		im.progress("[%d/%d] video %s %q: %s %s", i+1, len(src.videos), v.ID, v.Title, it.Status, it.Reason)
		rep.add(it)
		if it.Status != "imported" && it.Status != "skipped" {
			continue
		}
		for _, s := range v.Subtitles {
			rep.add(im.subtitle(ctx, q, t.ID, v, s))
		}
		if v.Poster != nil && v.Poster.Original != "" {
			rep.add(im.poster(ctx, q, t.ID, v, *v.Poster))
		}
	}
	rep.FinishedAt = time.Now().UTC()
	b, _ := json.Marshal(rep)
	if err := q.FinishImportRun(ctx, db.FinishImportRunParams{ID: run.ID, Report: b}); err != nil {
		return rep, err
	}
	return rep, nil
}

// read collects projects, folders (parents first) and full video objects.
func (im *Importer) read(ctx context.Context, o Options) (snapshot, error) {
	var s snapshot
	ps, err := im.Client.Projects(ctx)
	if err != nil {
		return s, fmt.Errorf("projects: %w", err)
	}
	for _, p := range ps {
		if len(o.Projects) == 0 || slices.Contains(o.Projects, p.ID) {
			s.projects = append(s.projects, p)
		}
	}
	for _, p := range s.projects {
		fs, err := im.Client.Folders(ctx, p.ID)
		if err != nil {
			return s, fmt.Errorf("folders of %s: %w", p.ID, err)
		}
		s.folders = append(s.folders, orderFolders(p.ID, fs)...)
		vs, err := im.Client.VideoIDs(ctx, p.ID)
		if err != nil {
			return s, fmt.Errorf("videos of %s: %w", p.ID, err)
		}
		for _, lv := range vs {
			v, err := im.Client.Video(ctx, lv.ID)
			if err != nil {
				return s, fmt.Errorf("video %s: %w", lv.ID, err)
			}
			if v.ProjectID == "" {
				v.ProjectID = p.ID
			}
			if len(v.Subtitles) == 0 {
				if subs, err := im.Client.Subtitles(ctx, v.ID); err == nil {
					v.Subtitles = subs
				}
			}
			s.videos = append(s.videos, v)
		}
	}
	return s, nil
}

// orderFolders puts parents before children; parent_id equal to the project (or null) is the top.
func orderFolders(projectID string, fs []Folder) []Folder {
	byID := map[string]Folder{}
	for _, f := range fs {
		byID[f.ID] = f
	}
	depth := func(f Folder) int {
		d := 0
		for f.ParentID != nil && *f.ParentID != projectID && d < 100 {
			p, ok := byID[*f.ParentID]
			if !ok {
				break
			}
			f, d = p, d+1
		}
		return d
	}
	out := slices.Clone(fs)
	sort.SliceStable(out, func(i, j int) bool { return depth(out[i]) < depth(out[j]) })
	return out
}

// aliases returns the extra public ids of a video: its numeric short id and any non-UUID id in
// its play/embed links (old numeric links, base58 ids that are not our UUID encoding).
func aliases(v Video) []string {
	set := map[string]bool{}
	if v.ShortID != nil && *v.ShortID > 0 {
		set[strconv.FormatInt(*v.ShortID, 10)] = true
	}
	for _, l := range []string{v.PlayLink, v.EmbedLink} {
		u, err := url.Parse(l)
		if err != nil || u.Path == "" {
			continue
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		id := parts[len(parts)-1]
		switch {
		case id == "" || strings.EqualFold(id, v.ID):
		case isDigits(id):
			set[id] = true
		case (len(id) == 21 || len(id) == 22) && base58UUID(id) != strings.ToLower(v.ID):
			set[id] = true
		}
	}
	out := make([]string, 0, len(set))
	for a := range set {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

func isDigits(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

const b58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// base58UUID decodes a base58 id to a dashed UUID ("" if it is not one).
func base58UUID(s string) string {
	n := new(big.Int)
	for i := 0; i < len(s); i++ {
		d := strings.IndexByte(b58, s[i])
		if d < 0 {
			return ""
		}
		n.Mul(n, big.NewInt(58)).Add(n, big.NewInt(int64(d)))
	}
	if n.BitLen() > 128 {
		return ""
	}
	h := hex.EncodeToString(n.FillBytes(make([]byte, 16)))
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// done reports whether a source object was already imported into this tenant.
func done(ctx context.Context, q *db.Queries, tenantID, kind, id string) bool {
	it, err := q.GetImportItem(ctx, db.GetImportItemParams{TenantID: tenantID, Source: source, Kind: kind, SourceID: id})
	return err == nil && it.Status == "done"
}

// ours reports whether an existing object with this id was created by an import into tenantID.
func ours(ctx context.Context, q *db.Queries, tenantID, kind, id string) bool {
	it, err := q.GetImportItem(ctx, db.GetImportItemParams{TenantID: tenantID, Source: source, Kind: kind, SourceID: id})
	return err == nil && it.TargetID != nil && strings.EqualFold(*it.TargetID, id)
}

// collisions checks every id and alias before anything is written.
func (im *Importer) collisions(ctx context.Context, q *db.Queries, tenantID string, s snapshot) ([]Collision, error) {
	var out []Collision
	checkFolder := func(kind, id string) error {
		owner, err := q.FolderOwner(ctx, strings.ToLower(id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if owner.TenantID != tenantID || !ours(ctx, q, tenantID, kind, id) {
			out = append(out, Collision{Kind: kind, ID: id, Reason: "a folder or project with this id already exists"})
		}
		return nil
	}
	for _, p := range s.projects {
		if err := checkFolder("project", p.ID); err != nil {
			return nil, err
		}
	}
	for _, f := range s.folders {
		if err := checkFolder("folder", f.ID); err != nil {
			return nil, err
		}
	}
	for _, v := range s.videos {
		for _, pub := range append([]string{strings.ToLower(v.ID)}, aliases(v)...) {
			row, err := q.ResolveVideoPublicID(ctx, pub)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if row.TenantID != tenantID || !strings.EqualFold(row.VideoID, v.ID) || !ours(ctx, q, tenantID, "video", v.ID) {
				out = append(out, Collision{Kind: "video", ID: pub, Reason: "already used by video " + row.VideoID})
			}
		}
	}
	return out, nil
}

// plan fills a dry-run report.
func (im *Importer) plan(ctx context.Context, q *db.Queries, tenantID string, s snapshot, rep *Report) {
	status := func(kind, id string) string {
		if done(ctx, q, tenantID, kind, id) {
			return "skipped"
		}
		return "would_import"
	}
	for _, p := range s.projects {
		rep.add(Item{Kind: "project", SourceID: p.ID, Title: p.Name, Status: status("project", p.ID)})
	}
	for _, f := range s.folders {
		rep.add(Item{Kind: "folder", SourceID: f.ID, Title: f.Name, Status: status("folder", f.ID)})
	}
	for _, v := range s.videos {
		it := Item{Kind: "video", SourceID: v.ID, Title: v.Title, Status: status("video", v.ID)}
		if it.Status == "would_import" && pickAsset(v) == nil {
			it.Status, it.Reason = "not_downloadable", "the API offers no download link for this video"
		}
		rep.add(it)
		for _, sub := range v.Subtitles {
			rep.add(Item{Kind: "subtitle", SourceID: sub.ID, Title: v.Title + " / " + sub.Language, Status: status("subtitle", sub.ID)})
		}
		if v.Poster != nil && v.Poster.Original != "" {
			rep.add(Item{Kind: "poster", SourceID: v.Poster.ID, Title: v.Title, Status: status("poster", v.Poster.ID)})
		}
	}
}

func (im *Importer) record(ctx context.Context, q *db.Queries, tenantID, kind, id string, target *string, it Item) Item {
	st := it.Status
	if st == "imported" {
		st = "done"
	}
	if st == "skipped" {
		return it
	}
	reason := it.Reason
	if len(reason) > 2000 {
		reason = reason[:2000]
	}
	_ = q.SetImportItem(ctx, db.SetImportItemParams{TenantID: tenantID, Source: source, Kind: kind, SourceID: id,
		TargetID: target, Status: st, Detail: reason})
	return it
}

func failed(it Item, err error) Item {
	it.Status, it.Reason = "failed", err.Error()
	return it
}

func (im *Importer) project(ctx context.Context, q *db.Queries, tenantID string, p Project) Item {
	it := Item{Kind: "project", SourceID: p.ID, Title: p.Name}
	if done(ctx, q, tenantID, "project", p.ID) {
		it.Status = "skipped"
		return it
	}
	privacy := p.PrivacyType
	if privacy != "nowhere" && privacy != "custom" {
		privacy = "anywhere"
	}
	domains, err := tenant.NormalizeDomains(p.PrivacyDomains)
	if err != nil {
		return im.record(ctx, q, tenantID, "project", p.ID, nil, failed(it, fmt.Errorf("privacy domains: %w", err)))
	}
	id := strings.ToLower(p.ID)
	if _, err := folder.New(im.Pool).Create(ctx, folder.CreateParams{ID: &id, TenantID: tenantID, Name: p.Name, Kind: folder.KindProject,
		PrivacyType: privacy, PrivacyDomains: domains}); err != nil {
		return im.record(ctx, q, tenantID, "project", p.ID, nil, failed(it, err))
	}
	it.Status = "imported"
	return im.record(ctx, q, tenantID, "project", p.ID, &id, it)
}

func (im *Importer) folder(ctx context.Context, q *db.Queries, tenantID string, f Folder) Item {
	it := Item{Kind: "folder", SourceID: f.ID, Title: f.Name}
	if done(ctx, q, tenantID, "folder", f.ID) {
		it.Status = "skipped"
		return it
	}
	parent := strings.ToLower(f.ProjectID)
	if f.ParentID != nil && *f.ParentID != "" && !strings.EqualFold(*f.ParentID, f.ProjectID) {
		parent = strings.ToLower(*f.ParentID)
	}
	if !done(ctx, q, tenantID, "project", f.ProjectID) {
		if !done(ctx, q, tenantID, "folder", parent) {
			return im.record(ctx, q, tenantID, "folder", f.ID, nil, failed(it, errors.New("its parent was not imported")))
		}
	}
	id := strings.ToLower(f.ID)
	if _, err := folder.New(im.Pool).Create(ctx, folder.CreateParams{ID: &id, TenantID: tenantID, ParentID: &parent, Name: f.Name}); err != nil {
		return im.record(ctx, q, tenantID, "folder", f.ID, nil, failed(it, err))
	}
	it.Status = "imported"
	return im.record(ctx, q, tenantID, "folder", f.ID, &id, it)
}

// pickAsset prefers the original file, then the largest rendition with a download link.
func pickAsset(v Video) *Asset {
	var best *Asset
	height := func(a Asset) int {
		_, h, _ := strings.Cut(a.Resolution, "x")
		n, _ := strconv.Atoi(h)
		if n == 0 {
			n, _ = strconv.Atoi(strings.TrimSuffix(a.Quality, "p"))
		}
		return n
	}
	for i := range v.Assets {
		a := &v.Assets[i]
		if a.DownloadLink == "" {
			continue
		}
		if a.Quality == "original" {
			return a
		}
		if best == nil || height(*a) > height(*best) {
			best = a
		}
	}
	return best
}

type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (im *Importer) video(ctx context.Context, q *db.Queries, tenantID string, v Video, maxBytes int64) Item {
	it := Item{Kind: "video", SourceID: v.ID, Title: v.Title}
	if done(ctx, q, tenantID, "video", v.ID) {
		it.Status = "skipped"
		return it
	}
	asset := pickAsset(v)
	if asset == nil {
		it.Status, it.Reason = "not_downloadable", "the API offers no download link for this video"
		return im.record(ctx, q, tenantID, "video", v.ID, nil, it)
	}
	id := strings.ToLower(v.ID)
	folderID := strings.ToLower(v.ProjectID)
	if v.FolderID != nil && *v.FolderID != "" {
		folderID = strings.ToLower(*v.FolderID)
	}
	cur, err := q.GetTenantVideo(ctx, db.GetTenantVideoParams{ID: id, TenantID: tenantID})
	switch {
	case errors.Is(err, pgx.ErrNoRows): // a new video
		title := v.Title
		if strings.TrimSpace(title) == "" {
			title = "Video"
		}
		if cur, _, err = im.Videos.CreateIn(ctx, video.CreateParams{ID: &id, TenantID: tenantID, FolderID: &folderID, Title: title}); err != nil {
			return im.record(ctx, q, tenantID, "video", v.ID, nil, failed(it, err))
		}
	case err != nil:
		return im.record(ctx, q, tenantID, "video", v.ID, nil, failed(it, err))
	case cur.Status != string(video.StatusCreated): // an earlier attempt already delivered the file
		it.Status = "imported"
		return im.record(ctx, q, tenantID, "video", v.ID, &id, it)
	}
	p := video.DetailsPatch{Description: &v.Description, Subtitle: &v.Subtitle, Tags: v.Tags}
	if v.PrivacyType == "anywhere" || v.PrivacyType == "nowhere" || v.PrivacyType == "custom" {
		domains, derr := tenant.NormalizeDomains(v.PrivacyDomains)
		if derr == nil {
			p.SetPrivacy, p.PrivacyType, p.PrivacyDomains = true, &v.PrivacyType, domains
		}
	}
	if _, err := im.Videos.UpdateDetails(ctx, tenantID, id, p); err != nil {
		return im.record(ctx, q, tenantID, "video", v.ID, &id, failed(it, err))
	}
	for _, a := range aliases(v) {
		if _, err := q.AddVideoAlias(ctx, db.AddVideoAliasParams{PublicID: a, TenantID: tenantID, VideoID: id, Source: source}); err != nil {
			if row, rerr := q.ResolveVideoPublicID(ctx, a); rerr != nil || row.VideoID != id {
				return im.record(ctx, q, tenantID, "video", v.ID, &id, failed(it, fmt.Errorf("alias %s: %w", a, err)))
			}
		}
	}
	rc, _, err := im.Fetch.Open(ctx, asset.DownloadLink, maxBytes)
	if err != nil {
		return im.record(ctx, q, tenantID, "video", v.ID, &id, failed(it, fmt.Errorf("download: %w", err)))
	}
	cr := &counter{r: rc}
	err = im.Store.Put(ctx, storage.UploadKey(id), cr)
	_ = rc.Close()
	if err == nil && cr.n == 0 {
		err = errors.New("empty file")
	}
	if err != nil {
		_ = im.Store.Delete(ctx, storage.UploadKey(id))
		return im.record(ctx, q, tenantID, "video", v.ID, &id, failed(it, fmt.Errorf("download: %w", err)))
	}
	if _, err := im.Videos.BeginUpload(ctx, tenantID, id, cr.n); err != nil {
		return im.record(ctx, q, tenantID, "video", v.ID, &id, failed(it, err))
	}
	if _, err := im.Videos.CompleteUpload(ctx, id, cr.n); err != nil {
		return im.record(ctx, q, tenantID, "video", v.ID, &id, failed(it, err))
	}
	it.Status = "imported"
	return im.record(ctx, q, tenantID, "video", v.ID, &id, it)
}

const maxSubtitleBytes = 8 << 20

func (im *Importer) subtitle(ctx context.Context, q *db.Queries, tenantID string, v Video, s Subtitle) Item {
	it := Item{Kind: "subtitle", SourceID: s.ID, Title: v.Title + " / " + s.Language}
	if done(ctx, q, tenantID, "subtitle", s.ID) {
		it.Status = "skipped"
		return it
	}
	if s.URL == "" {
		return im.record(ctx, q, tenantID, "subtitle", s.ID, nil, failed(it, errors.New("no file url")))
	}
	rc, _, err := im.Fetch.Open(ctx, s.URL, maxSubtitleBytes)
	if err != nil {
		return im.record(ctx, q, tenantID, "subtitle", s.ID, nil, failed(it, err))
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		return im.record(ctx, q, tenantID, "subtitle", s.ID, nil, failed(it, err))
	}
	vv, err := im.Videos.GetAny(ctx, strings.ToLower(v.ID))
	if err != nil {
		return im.record(ctx, q, tenantID, "subtitle", s.ID, nil, failed(it, err))
	}
	st, err := im.Tracks.AddSubtitle(ctx, vv, tracks.SubtitleInput{Language: strings.ToLower(s.Language), Label: strings.TrimSpace(s.Description), Data: data})
	if err != nil {
		return im.record(ctx, q, tenantID, "subtitle", s.ID, nil, failed(it, err))
	}
	it.Status = "imported"
	return im.record(ctx, q, tenantID, "subtitle", s.ID, &st.ID, it)
}

func (im *Importer) poster(ctx context.Context, q *db.Queries, tenantID string, v Video, p Poster) Item {
	it := Item{Kind: "poster", SourceID: p.ID, Title: v.Title}
	if done(ctx, q, tenantID, "poster", p.ID) {
		it.Status = "skipped"
		return it
	}
	img, err := im.Fetch.ImageJPEG(ctx, p.Original)
	if err != nil {
		return im.record(ctx, q, tenantID, "poster", p.ID, nil, failed(it, err))
	}
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = (b[6]&0x0f)|0x40, (b[8]&0x3f)|0x80
	h := hex.EncodeToString(b[:])
	id := h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
	vid := strings.ToLower(v.ID)
	key := storage.ExtraPosterKey(vid, id)
	if err := im.Store.Put(ctx, key, strings.NewReader(string(img))); err != nil {
		return im.record(ctx, q, tenantID, "poster", p.ID, nil, failed(it, err))
	}
	if _, err := q.CreateImportedPoster(ctx, db.CreateImportedPosterParams{ID: id, TenantID: tenantID, VideoID: vid, Active: true, StorageKey: &key}); err != nil {
		return im.record(ctx, q, tenantID, "poster", p.ID, nil, failed(it, err))
	}
	it.Status = "imported"
	return im.record(ctx, q, tenantID, "poster", p.ID, &id, it)
}
