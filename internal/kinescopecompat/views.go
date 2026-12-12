package kinescopecompat

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"media-service/internal/auth"
	"media-service/internal/db"
	"media-service/internal/kinescopecompat/kstatus"
	"media-service/internal/video"
)

// JSON views. Field sets and types follow docs/kinescope-compat/kinescope-compat.yaml exactly
// (the contract tests reject extra or missing fields).

type projectJSON struct {
	ID                  string       `json:"id"`
	Name                string       `json:"name"`
	PrivacyType         string       `json:"privacy_type"`
	PrivacyDomains      []string     `json:"privacy_domains"`
	PrivacyEmailDomains []string     `json:"privacy_email_domains"`
	PrivacyShare        struct{}     `json:"privacy_share"`
	PlayerID            *string      `json:"player_id"`
	Favorite            bool         `json:"favorite"`
	Size                int64        `json:"size"`
	ItemsCount          int64        `json:"items_count"`
	Encrypted           bool         `json:"encrypted"`
	Folders             []folderJSON `json:"folders"`
	CreatedAt           string       `json:"created_at"`
	UpdatedAt           *string      `json:"updated_at"`
}

type folderJSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	ProjectID  string  `json:"project_id"`
	ParentID   *string `json:"parent_id"`
	Size       int64   `json:"size"`
	ItemsCount int64   `json:"items_count"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  *string `json:"updated_at"`
	DeletedAt  *string `json:"deleted_at"`
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (f *forest) projectView(id string) projectJSON {
	p := projectJSON{ID: id, PrivacyDomains: []string{}, PrivacyEmailDomains: []string{}, Folders: []folderJSON{}}
	if id == f.defaultP {
		p.Name, p.PrivacyType, p.CreatedAt = "Default", "anywhere", ts(f.tenant.CreatedAt)
		p.UpdatedAt = tsp(&f.tenant.UpdatedAt)
	} else {
		x := f.byID[id]
		p.Name, p.PrivacyType, p.PrivacyDomains = x.Name, x.PrivacyType, nonNil(x.PrivacyDomains)
		p.CreatedAt, p.UpdatedAt = ts(x.CreatedAt), tsp(&x.UpdatedAt)
	}
	ids, root := f.projectVideoFolders(id)
	p.ItemsCount, p.Size = f.totals(ids, root)
	for _, x := range f.projectFolders(id) {
		p.Folders = append(p.Folders, f.folderView(x))
	}
	return p
}

func (f *forest) folderView(x db.Folder) folderJSON {
	project := f.projectOfFolder(x.ID)
	var parent *string
	if x.ParentID != nil && !f.isProject(*x.ParentID) {
		parent = x.ParentID
	}
	items, size := f.totals(f.subtree(x.ID), false)
	return folderJSON{ID: x.ID, Name: x.Name, ProjectID: project, ParentID: parent, Size: size, ItemsCount: items,
		CreatedAt: ts(x.CreatedAt), UpdatedAt: tsp(&x.UpdatedAt)}
}

// projectPrivacy returns the effective privacy of a project.
func (f *forest) projectPrivacy(projectID string) (string, []string) {
	if x, ok := f.byID[projectID]; ok && x.Kind == "project" {
		return x.PrivacyType, nonNil(x.PrivacyDomains)
	}
	return "anywhere", []string{}
}

type assetJSON struct {
	ID           string  `json:"id"`
	VideoID      string  `json:"video_id"`
	OriginalName string  `json:"original_name"`
	FileSize     int64   `json:"file_size"`
	Filetype     string  `json:"filetype"`
	Quality      string  `json:"quality"`
	Resolution   string  `json:"resolution"`
	URL          string  `json:"url"`
	DownloadLink string  `json:"download_link"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    *string `json:"updated_at"`
	DeletedAt    *string `json:"deleted_at"`
}

type audioJSON struct {
	ID           string `json:"id"`
	Language     string `json:"language"`
	Label        string `json:"label"`
	FileSize     int64  `json:"file_size"`
	Filetype     string `json:"filetype"`
	OriginalName string `json:"original_name"`
	DownloadLink string `json:"download_link"`
}

type chaptersJSON struct {
	Items      []struct{} `json:"items"`
	Enabled    bool       `json:"enabled"`
	ShowOnLoad bool       `json:"show_on_load"`
}

type posterJSON struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	FromTime float64 `json:"from_time"`
	ToTime   float64 `json:"to_time"`
	Status   string  `json:"status"`
	Active   bool    `json:"active"`
	Original string  `json:"original"`
	MD       string  `json:"md"`
	SM       string  `json:"sm"`
	XS       string  `json:"xs"`
}

type subtitleJSON struct {
	ID          string  `json:"id"`
	VideoID     string  `json:"video_id"`
	Description string  `json:"description"`
	Language    string  `json:"language"`
	File        string  `json:"file"`
	FileName    *string `json:"file_name"`
	HLSFile     string  `json:"hls_file"`
	URL         string  `json:"url"`
}

type videoJSON struct {
	ID                         string         `json:"id"`
	ProjectID                  string         `json:"project_id"`
	FolderID                   *string        `json:"folder_id"`
	Version                    int32          `json:"version"`
	Title                      string         `json:"title"`
	Subtitle                   string         `json:"subtitle"`
	Description                string         `json:"description"`
	Status                     string         `json:"status"`
	Progress                   int            `json:"progress"`
	Duration                   float64        `json:"duration"`
	Assets                     []assetJSON    `json:"assets"`
	HasAudio                   bool           `json:"has_audio"`
	AudioTracks                []audioJSON    `json:"audio_tracks,omitempty"`
	Chapters                   chaptersJSON   `json:"chapters"`
	PrivacyType                string         `json:"privacy_type"`
	PrivacyDomains             []string       `json:"privacy_domains"`
	PrivacyEmailDomains        []string       `json:"privacy_email_domains"`
	PrivacyShare               struct{}       `json:"privacy_share"`
	Poster                     *posterJSON    `json:"poster"`
	AdditionalMaterials        []struct{}     `json:"additional_materials"`
	AdditionalMaterialsEnabled bool           `json:"additional_materials_enabled"`
	AnnotationTextEnabled      bool           `json:"annotation_text_enabled"`
	AnnotationVideoEnabled     bool           `json:"annotation_video_enabled"`
	PlayLink                   string         `json:"play_link"`
	EmbedLink                  string         `json:"embed_link"`
	HLSLink                    string         `json:"hls_link"`
	Subtitles                  []subtitleJSON `json:"subtitles"`
	SubtitlesEnabled           bool           `json:"subtitles_enabled"`
	Tags                       []string       `json:"tags"`
	PlayerID                   *string        `json:"player_id"`
	ShortID                    *int64         `json:"short_id,omitempty"`
	CreatedAt                  string         `json:"created_at"`
	UpdatedAt                  *string        `json:"updated_at"`
	DeletedAt                  *string        `json:"deleted_at"`
}

// mediaURL is a signed, short-lived nginx URL to a file of a video. Always an open link, also
// for tenants with the HLS origin lock: compatibility API customers play these in players of
// their own (and the stable hls_link and poster redirects lead here), ADR 0018.
func (a *api) mediaURL(videoID, file string) string {
	exp := a.now().Add(a.linkTTL).Truncate(time.Minute).Add(time.Minute) // stable for a minute: cacheable
	return a.mediaBase + a.links.PrefixFor(videoID, exp, auth.LinkOpen) + "/" + file
}

func playable(v db.Video) bool { return v.Status == string(video.StatusReady) && v.DeletedAt == nil }

// hlsLink follows the tenant's compat_stable_hls_link setting (decision D6, contract §7.2).
func (a *api) hlsLink(t db.Tenant, v db.Video) string {
	if !playable(v) {
		return ""
	}
	if t.CompatStableHlsLink {
		return a.playerBase + "/" + v.ID + "/master.m3u8"
	}
	return a.mediaURL(v.ID, "master.m3u8")
}

func (a *api) posterView(p db.Poster) posterJSON {
	out := posterJSON{ID: p.ID, Type: "image", FromTime: p.FromTime, ToTime: p.FromTime, Status: p.Status, Active: p.Active}
	if p.Status == "done" {
		file := "poster.jpg"
		if p.StorageKey != nil {
			file = "posters/" + p.ID + ".jpg"
		}
		u := a.mediaURL(p.VideoID, file)
		out.Original, out.MD, out.SM, out.XS = u, u, u, u // one size is produced (contract §9)
	}
	return out
}

func (a *api) subtitleView(ctx context.Context, t db.SubtitleTrack) (subtitleJSON, error) {
	name := t.ID + ".vtt"
	out := subtitleJSON{ID: t.ID, VideoID: t.VideoID, Description: t.Label, Language: t.Language, FileName: &name}
	key, ok, err := a.tracks.FullVTTKey(ctx, t)
	if err != nil {
		return out, err
	}
	if ok {
		out.URL = a.mediaURL(t.VideoID, strings.TrimPrefix(key, "videos/"+t.VideoID+"/"))
	}
	return out, nil
}

// videoViews builds the video objects of a page in a fixed number of queries.
func (a *api) videoViews(ctx context.Context, t db.Tenant, f *forest, vs []db.Video) ([]videoJSON, error) {
	ids := make([]string, len(vs))
	for i, v := range vs {
		ids[i] = v.ID
	}
	rends, err := a.q.CompatRenditionsByVideos(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("renditions: %w", err)
	}
	posters, err := a.q.CompatActivePostersByVideos(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("posters: %w", err)
	}
	subs, err := a.q.CompatSubtitlesByVideos(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("subtitles: %w", err)
	}
	audio, err := a.q.CompatAudioByVideos(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("audio: %w", err)
	}
	aliases, err := a.q.CompatAliasesByVideos(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("aliases: %w", err)
	}
	out := make([]videoJSON, 0, len(vs))
	for _, v := range vs {
		j := a.baseVideoView(t, f, v)
		done, planned := 0, 0
		for _, r := range rends {
			if r.VideoID != v.ID {
				continue
			}
			planned++
			if r.Status != "ready" {
				continue
			}
			done++
			var size int64
			if r.SizeBytes != nil {
				size = *r.SizeBytes
			}
			j.Assets = append(j.Assets, assetJSON{ID: r.ID, VideoID: v.ID, OriginalName: r.Name, FileSize: size,
				Filetype: "hls", Quality: r.Name, Resolution: fmt.Sprintf("%dx%d", r.Width, r.Height),
				CreatedAt: ts(r.CreatedAt), UpdatedAt: tsp(&r.UpdatedAt)})
		}
		st := video.State{Status: video.Status(v.Status), Partial: v.Partial}
		j.Progress = kstatus.Progress(st, done, planned)
		for _, p := range posters {
			if p.VideoID == v.ID {
				pv := a.posterView(p)
				j.Poster = &pv
			}
		}
		for _, s := range subs {
			if s.VideoID == v.ID {
				sv, err := a.subtitleView(ctx, s)
				if err != nil {
					return nil, err
				}
				j.Subtitles = append(j.Subtitles, sv)
			}
		}
		j.SubtitlesEnabled = len(j.Subtitles) > 0
		for _, at := range audio {
			if at.VideoID != v.ID {
				continue
			}
			var size int64
			if at.SizeBytes != nil {
				size = *at.SizeBytes
			}
			j.AudioTracks = append(j.AudioTracks, audioJSON{ID: at.ID, Language: at.Language, Label: at.Label,
				FileSize: size, Filetype: "aac", OriginalName: at.Label})
		}
		j.HasAudio = len(j.AudioTracks) > 0 || (v.AudioLayout == "muxed" && strings.Contains(string(v.SourceMetadata), `"audio`))
		for _, al := range aliases {
			if al.VideoID == v.ID && isNumericAlias(al.PublicID) {
				if n, err := strconv.ParseInt(al.PublicID, 10, 64); err == nil {
					j.ShortID = &n
				}
			}
		}
		out = append(out, j)
	}
	return out, nil
}

func (a *api) baseVideoView(t db.Tenant, f *forest, v db.Video) videoJSON {
	project, folderID := f.place(v.FolderID)
	privacy, domains := f.projectPrivacy(project)
	if v.PrivacyType != nil {
		privacy, domains = *v.PrivacyType, nonNil(v.PrivacyDomains)
	}
	var dur float64
	if v.DurationSeconds != nil {
		dur = *v.DurationSeconds
	}
	return videoJSON{
		ID: v.ID, ProjectID: project, FolderID: folderID, Version: v.Version, Title: v.Title, Subtitle: v.Subtitle,
		Description: v.Description,
		Status:      kstatus.Of(video.State{Status: video.Status(v.Status), Partial: v.Partial}, v.FailureReason, t.CompatStrictDone),
		Duration:    dur, Assets: []assetJSON{}, Chapters: chaptersJSON{Items: []struct{}{}},
		PrivacyType: privacy, PrivacyDomains: domains, PrivacyEmailDomains: []string{},
		AdditionalMaterials: []struct{}{},
		PlayLink:            a.playerBase + "/" + v.ID, EmbedLink: a.playerBase + "/embed/" + v.ID, HLSLink: a.hlsLink(t, v),
		Subtitles: []subtitleJSON{}, Tags: nonNil(v.Tags),
		CreatedAt: ts(v.CreatedAt), UpdatedAt: tsp(&v.UpdatedAt), DeletedAt: tsp(v.DeletedAt),
	}
}
