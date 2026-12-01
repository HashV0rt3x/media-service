// Package folder owns the rules for a tenant's nested folders (and Kinescope-compatible
// projects, which are root folders with kind = 'project'): name normalisation, depth limit,
// cycle-free moves, same-tenant parents and deletion. The admin panel and the compatibility API
// both go through it; the database additionally enforces tenant consistency with composite keys.
package folder

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"media-service/internal/db"
)

// Limits.
const (
	MaxDepth = 20
	MaxName  = 255
)

// Kinds.
const (
	KindFolder  = "folder"
	KindProject = "project"
)

// Errors returned by the service.
var (
	ErrNotFound = errors.New("folder not found")
	ErrName     = errors.New("invalid folder name (1–255 characters, no / or \\)")
	ErrDepth    = fmt.Errorf("folders nested too deeply (max %d)", MaxDepth)
	ErrExists   = errors.New("a folder with this name already exists here")
	ErrCycle    = errors.New("a folder cannot be moved into itself or a descendant")
	ErrNotEmpty = errors.New("folder is not empty")
	ErrProject  = errors.New("projects exist only at the top level")
)

// CleanName normalises a folder name typed by a user or taken from a dropped directory:
// trimmed, control characters and slashes replaced, at most 255 characters.
func CleanName(s string) (string, bool) {
	s = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(s))
	if utf8.RuneCountInString(s) > MaxName {
		s = string([]rune(s)[:MaxName])
	}
	s = strings.TrimSpace(s)
	return s, s != "" && s != "." && s != ".."
}

// IsUnique reports a unique-constraint violation.
func IsUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// VideoDeleter soft-deletes one video (video.Service.Delete).
type VideoDeleter interface {
	Delete(ctx context.Context, tenantID, videoID string) error
}

// Service implements folder operations.
type Service struct {
	q *db.Queries
}

// New returns a Service.
func New(pool *pgxpool.Pool) *Service { return &Service{q: db.New(pool)} }

// Get returns a folder of tenantID (ErrNotFound for another tenant's folder).
func (s *Service) Get(ctx context.Context, tenantID, id string) (db.Folder, error) {
	f, err := s.q.GetFolder(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && f.TenantID != tenantID {
		return db.Folder{}, ErrNotFound
	}
	if err != nil {
		return db.Folder{}, fmt.Errorf("get folder: %w", err)
	}
	return f, nil
}

// Depth is the number of levels from the root down to folder id (root children: 1).
func (s *Service) Depth(ctx context.Context, id *string) (int, error) {
	if id == nil {
		return 0, nil
	}
	anc, err := s.q.FolderAncestors(ctx, *id)
	if err != nil {
		return 0, fmt.Errorf("folder ancestors: %w", err)
	}
	return len(anc), nil
}

// CreateParams describes a new folder or project.
type CreateParams struct {
	ID       *string // optional: keep an existing id (importer); nil = new random id
	TenantID string
	ParentID *string // must belong to TenantID
	Name     string
	Kind     string // KindFolder (default) or KindProject
	// Project privacy (contract §10); ignored for folders.
	PrivacyType    string
	PrivacyDomains []string
}

// Create validates and inserts a folder.
func (s *Service) Create(ctx context.Context, p CreateParams) (db.Folder, error) {
	name, ok := CleanName(p.Name)
	if !ok {
		return db.Folder{}, ErrName
	}
	kind := p.Kind
	if kind == "" {
		kind = KindFolder
	}
	privacy, domains := "anywhere", []string{}
	if kind == KindProject {
		if p.ParentID != nil {
			return db.Folder{}, ErrProject
		}
		if p.PrivacyType != "" {
			privacy = p.PrivacyType
		}
		if p.PrivacyDomains != nil {
			domains = p.PrivacyDomains
		}
	}
	if p.ParentID != nil {
		if _, err := s.Get(ctx, p.TenantID, *p.ParentID); err != nil { // the parent must be the tenant's
			return db.Folder{}, err
		}
	}
	if d, err := s.Depth(ctx, p.ParentID); err != nil {
		return db.Folder{}, err
	} else if d+1 > MaxDepth {
		return db.Folder{}, ErrDepth
	}
	f, err := s.q.CreateFolderOfKind(ctx, db.CreateFolderOfKindParams{
		ID: p.ID, TenantID: p.TenantID, ParentID: p.ParentID, Name: name, Kind: kind, PrivacyType: privacy, PrivacyDomains: domains,
	})
	if IsUnique(err) {
		return db.Folder{}, ErrExists
	}
	if err != nil {
		return db.Folder{}, fmt.Errorf("create folder: %w", err)
	}
	return f, nil
}

// Rename changes a folder's name.
func (s *Service) Rename(ctx context.Context, f db.Folder, newName string) (db.Folder, error) {
	name, ok := CleanName(newName)
	if !ok {
		return db.Folder{}, ErrName
	}
	err := s.q.RenameFolder(ctx, db.RenameFolderParams{ID: f.ID, Name: name})
	if IsUnique(err) {
		return db.Folder{}, ErrExists
	}
	if err != nil {
		return db.Folder{}, fmt.Errorf("rename folder: %w", err)
	}
	f.Name = name
	return f, nil
}

// Move re-parents f below target (nil = tenant root). The target must be f's tenant's; moving
// into itself or a descendant, or deeper than MaxDepth, is refused.
func (s *Service) Move(ctx context.Context, f db.Folder, target *string) error {
	if f.Kind == KindProject && target != nil {
		return ErrProject
	}
	if target != nil {
		if _, err := s.Get(ctx, f.TenantID, *target); err != nil {
			return err
		}
	}
	sub, err := s.q.FolderSubtree(ctx, f.ID)
	if err != nil {
		return fmt.Errorf("folder subtree: %w", err)
	}
	height := 0
	for _, n := range sub {
		if target != nil && n.ID == *target {
			return ErrCycle
		}
		height = max(height, int(n.Depth))
	}
	if d, err := s.Depth(ctx, target); err != nil {
		return err
	} else if d+1+height > MaxDepth {
		return ErrDepth
	}
	err = s.q.MoveFolder(ctx, db.MoveFolderParams{ID: f.ID, ParentID: target})
	if IsUnique(err) {
		return ErrExists
	}
	if err != nil {
		return fmt.Errorf("move folder: %w", err)
	}
	return nil
}

// Contents returns the ids of f and every folder below it, and of the live videos in them.
func (s *Service) Contents(ctx context.Context, f db.Folder) (folderIDs, videoIDs []string, err error) {
	sub, err := s.q.FolderSubtree(ctx, f.ID)
	if err != nil {
		return nil, nil, fmt.Errorf("folder subtree: %w", err)
	}
	folderIDs = make([]string, 0, len(sub))
	for _, n := range sub {
		folderIDs = append(folderIDs, n.ID)
	}
	videoIDs, err = s.q.VideosInFolders(ctx, folderIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("videos in folders: %w", err)
	}
	return folderIDs, videoIDs, nil
}

// Delete removes f and its sub-folders. With recursive=false a folder that contains folders or
// live videos is refused with ErrNotEmpty and nothing changes; with recursive=true its videos are
// soft-deleted first (events and purge jobs like single deletes). Returns the counts removed.
func (s *Service) Delete(ctx context.Context, f db.Folder, videos VideoDeleter, recursive bool) (folders, vids int, err error) {
	ids, vidIDs, err := s.Contents(ctx, f)
	if err != nil {
		return 0, 0, err
	}
	if !recursive && (len(ids) > 1 || len(vidIDs) > 0) {
		return 0, 0, ErrNotEmpty
	}
	for _, id := range vidIDs {
		if err := videos.Delete(ctx, f.TenantID, id); err != nil {
			return 0, 0, fmt.Errorf("delete video %s: %w", id, err)
		}
	}
	if err := s.q.DeleteFolder(ctx, f.ID); err != nil {
		return 0, 0, fmt.Errorf("delete folder: %w", err)
	}
	return len(ids), len(vidIDs), nil
}

// Ensure is get-or-create of a child folder by name; a concurrent creator can make the first
// attempt see no row (statement snapshot), so it retries once.
func (s *Service) Ensure(ctx context.Context, tenantID string, parent *string, name string) (string, error) {
	p := db.EnsureFolderParams{TenantID: tenantID, ParentID: parent, Name: name}
	id, err := s.q.EnsureFolder(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		id, err = s.q.EnsureFolder(ctx, p)
	}
	if err != nil {
		return "", fmt.Errorf("ensure folder: %w", err)
	}
	return id, nil
}
