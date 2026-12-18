package projects

import (
	"context"
	"strings"

	"github.com/lib/pq"
)

// DirectoryEntry contains only the labels and navigation targets used by the
// Hosting picker. Keep repository data, release specs and credentials out.
type DirectoryEntry struct {
	ProjectID   string `db:"project_id" json:"project_id"`
	ProjectSlug string `db:"project_slug" json:"project_slug"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	ComponentID string `db:"component_id" json:"component_id,omitempty"`
	TargetID    string `db:"target_id" json:"target_id"`
}

type DirectoryPage struct {
	Services []DirectoryEntry `json:"services"`
	Next     string           `json:"next,omitempty"`
}

// Directory reads destinations across Production without loading a full
// environment (activity, health, links and traffic) for every project. Resolve
// each target again so a stale placement cannot link to a replacement machine.
func (s *Store) Directory(ctx context.Context, tenant, after string) (DirectoryPage, error) {
	return s.directory(ctx, tenant, after, productView{})
}

// DirectoryWithBuckets applies the same opt-in and visibility rule as the map.
func (s *Store) DirectoryWithBuckets(ctx context.Context, tenant, after, cell string) (DirectoryPage, error) {
	if err := s.checkBucketView(ctx, tenant, cell); err != nil {
		return DirectoryPage{}, err
	}
	return s.directory(ctx, tenant, after, productView{cell: cell})
}

func (s *Store) directory(ctx context.Context, tenant, after string, view productView) (DirectoryPage, error) {
	if s.For(tenant) == nil {
		return DirectoryPage{}, ErrNotFound
	}
	project, component, _ := strings.Cut(after, "/")
	if !validID(tenant) || (after != "" && (!validSlug.MatchString(project) || !validSlug.MatchString(component))) {
		return DirectoryPage{}, ErrInvalid
	}

	definitions := legacyDefinitions
	args := []any{tenant, project, component, pageSize + 1}
	if view.on() {
		definitions = visibleDefinitions
		args = append(args, view.cell, pq.Array(view.kinds()))
	}
	page := DirectoryPage{Services: []DirectoryEntry{}}
	err := s.DB.SelectContext(ctx, &page.Services, `
 SELECT p.id AS project_id, p.slug AS project_slug, c.slug, c.name, c.kind,
        COALESCE(s.id,d.id,c.resource_id::text) AS target_id,
        CASE WHEN c.environment_id IS NOT NULL THEN c.id ELSE '' END AS component_id
 FROM hosting_projects p
 JOIN hosting_environments e ON e.tenant_id=p.tenant_id AND e.project_id=p.id AND e.kind='production'
 JOIN (`+definitions+`) c ON c.tenant_id=p.tenant_id AND c.project_id=p.id
     AND (c.environment_id IS NULL OR c.environment_id=e.id)
 LEFT JOIN hosting_placements h ON h.tenant_id=p.tenant_id AND h.project_id=p.id
     AND h.environment_id=e.id AND h.component_id=c.id AND h.kind=c.kind
 LEFT JOIN sandbox_instances s ON s.id=h.sandbox_id AND s.workspace_incarnation=h.incarnation
     AND c.kind IN ('app','worker','sandbox') AND `+ownedMachine+`
 LEFT JOIN sandbox_app_services d ON d.tenant_id=p.tenant_id AND d.id=h.service_id
     AND d.kind=c.kind AND d.purge_after IS NULL
 WHERE p.tenant_id=$1 AND (p.slug,c.slug)>($2,$3) AND (s.id IS NOT NULL OR d.id IS NOT NULL
   OR c.resource_id IS NOT NULL AND `+liveProduct+`)
 ORDER BY p.slug,c.slug LIMIT $4`, args...)
	if err != nil {
		return DirectoryPage{}, err
	}
	if len(page.Services) > pageSize {
		page.Services = page.Services[:pageSize]
		last := page.Services[pageSize-1]
		page.Next = last.ProjectSlug + "/" + last.Slug
	}
	return page, nil
}
