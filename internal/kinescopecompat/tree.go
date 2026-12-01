package kinescopecompat

import (
	"context"
	"fmt"
	"slices"

	"media-service/internal/db"
	"media-service/internal/folder"
)

// forest is a tenant's folder tree in memory (tenants have hundreds of folders, not millions),
// with direct video counts. Decision D1: a project is a root folder of kind "project"; videos and
// folders outside every project belong to the tenant's virtual default project.
type forest struct {
	tenant   db.Tenant
	defaultP string
	byID     map[string]db.Folder
	children map[string][]string // parent id ("" = tenant root) → child ids
	items    map[string]int64    // folder id ("" = tenant root) → live videos directly in it
	size     map[string]int64
}

func (a *api) loadForest(ctx context.Context, t db.Tenant) (*forest, error) {
	fs, err := a.q.CompatTenantFolders(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("folders: %w", err)
	}
	stats, err := a.q.CompatFolderStats(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("folder stats: %w", err)
	}
	f := &forest{tenant: t, defaultP: defaultProjectID(t.ID), byID: map[string]db.Folder{},
		children: map[string][]string{}, items: map[string]int64{}, size: map[string]int64{}}
	for _, x := range fs {
		f.byID[x.ID] = x
		p := ""
		if x.ParentID != nil {
			p = *x.ParentID
		}
		f.children[p] = append(f.children[p], x.ID)
	}
	for _, s := range stats {
		k := ""
		if s.FolderID != nil {
			k = *s.FolderID
		}
		f.items[k], f.size[k] = s.Items, s.Size
	}
	return f, nil
}

// rootOf returns the root folder of id.
func (f *forest) rootOf(id string) db.Folder {
	x := f.byID[id]
	for x.ParentID != nil {
		x = f.byID[*x.ParentID]
	}
	return x
}

// isProject reports whether id is a real (non-default) project.
func (f *forest) isProject(id string) bool {
	x, ok := f.byID[id]
	return ok && x.Kind == folder.KindProject
}

// hasProject reports whether projectID is the default project or a real one.
func (f *forest) hasProject(projectID string) bool {
	return projectID == f.defaultP || f.isProject(projectID)
}

// projectOfFolder returns the project a folder belongs to.
func (f *forest) projectOfFolder(id string) string {
	if r := f.rootOf(id); r.Kind == folder.KindProject {
		return r.ID
	}
	return f.defaultP
}

// place maps a video's folder to (project_id, folder_id) of the compat API: a video directly in
// a project has folder_id null.
func (f *forest) place(folderID *string) (string, *string) {
	if folderID == nil {
		return f.defaultP, nil
	}
	if f.isProject(*folderID) {
		return *folderID, nil
	}
	return f.projectOfFolder(*folderID), folderID
}

// subtree returns id and every folder below it.
func (f *forest) subtree(id string) []string {
	out := []string{id}
	for i := 0; i < len(out); i++ {
		out = append(out, f.children[out[i]]...)
	}
	return out
}

// projectFolders returns the folders of a project (not the project's own root folder), in
// creation order.
func (f *forest) projectFolders(projectID string) []db.Folder {
	var ids []string
	if projectID == f.defaultP {
		for _, c := range f.children[""] {
			if f.byID[c].Kind != folder.KindProject {
				ids = append(ids, f.subtree(c)...)
			}
		}
	} else {
		ids = f.subtree(projectID)[1:]
	}
	out := make([]db.Folder, 0, len(ids))
	for _, id := range ids {
		out = append(out, f.byID[id])
	}
	slices.SortStableFunc(out, func(a, b db.Folder) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// projectVideoFolders returns the folder ids whose videos belong to the project; for the
// default project, includeRoot reports that tenant-root videos (folder NULL) belong too.
func (f *forest) projectVideoFolders(projectID string) (ids []string, includeRoot bool) {
	if projectID != f.defaultP {
		return f.subtree(projectID), false
	}
	for _, x := range f.projectFolders(projectID) {
		ids = append(ids, x.ID)
	}
	return ids, true
}

// totals returns live video count and size of folders (and the tenant root when root is set).
func (f *forest) totals(ids []string, root bool) (items, size int64) {
	for _, id := range ids {
		items += f.items[id]
		size += f.size[id]
	}
	if root {
		items += f.items[""]
		size += f.size[""]
	}
	return items, size
}

// inProject reports whether folder id belongs to projectID.
func (f *forest) inProject(id, projectID string) bool {
	_, ok := f.byID[id]
	return ok && !f.isProject(id) && f.projectOfFolder(id) == projectID
}

// projectRootParent is the parent folder id (nil = tenant root) that new top-level folders of a
// project get.
func (f *forest) projectRootParent(projectID string) *string {
	if projectID == f.defaultP {
		return nil
	}
	return &projectID
}
