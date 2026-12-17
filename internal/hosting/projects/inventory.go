package projects

import (
	"context"
	"strings"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

type Resource struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
	// Product is only in an include=products read, for a native kind.
	Product any `json:"product,omitempty" db:"-"`
}

type Suggestion struct {
	Repository string   `json:"repository"`
	SandboxIDs []string `json:"sandbox_ids"`
}

type Inventory struct {
	Resources   []Resource   `json:"resources"`
	Suggestions []Suggestion `json:"suggestions"`
	Next        string       `json:"next,omitempty"`
}

const inventorySQL = `SELECT * FROM (
 SELECT 'sandbox/'||s.id AS cursor, s.id, left(s.name,96) AS name, ` + machineKind + ` AS kind,
        left(s.lifecycle_state,32) AS status,
        CASE WHEN length(repo.source)<=512 THEN repo.source ELSE '' END AS repository
 FROM sandbox_instances s
 LEFT JOIN sandbox_apps a ON ` + originApp + `
 LEFT JOIN LATERAL (
     SELECT r.spec->>'repo' AS source FROM sandbox_app_releases r
     WHERE r.app_label=a.label
     ORDER BY (r.id IS NOT DISTINCT FROM COALESCE(a.active_release,a.port_release)) DESC,
              (r.id IS NOT DISTINCT FROM a.pending_release) DESC,r.created_at DESC,r.id DESC LIMIT 1
 ) repo ON true
 WHERE ` + ownedMachine + ` AND NOT (` + replica + `)
   AND NOT EXISTS (SELECT 1 FROM hosting_placements h WHERE h.tenant_id=$1
     AND h.sandbox_id=s.id AND h.incarnation=s.workspace_incarnation)
 UNION ALL
 SELECT 'service/'||d.id,d.id,d.name,d.kind,d.status,'' FROM sandbox_app_services d
 WHERE d.tenant_id=$1 AND d.purge_after IS NULL
   AND NOT EXISTS (SELECT 1 FROM hosting_placements h WHERE h.tenant_id=$1 AND h.service_id=d.id)
) resources WHERE cursor>$2 ORDER BY cursor LIMIT $3`

// Suggestions are derived only from the apps on this page. Never return a
// raw checkout URL, or create a durable repository binding from its name.
func (s *Store) Unplaced(ctx context.Context, tenant, after string) (Inventory, error) {
	if s.For(tenant) == nil {
		return Inventory{}, ErrNotFound
	}
	if !validID(tenant) || (after != "" && !validCursor(after)) {
		return Inventory{}, ErrInvalid
	}
	return s.unplaced(ctx, tenant, after, inventorySQL, productView{})
}

func (s *Store) unplaced(ctx context.Context, tenant, after, query string, v productView) (Inventory, error) {
	var rows []struct {
		Resource
		Cursor, Repository string
		Summary            *string
	}
	if err := s.DB.SelectContext(ctx, &rows, query, tenant, after, pageSize+1); err != nil {
		return Inventory{}, err
	}
	out := Inventory{Resources: []Resource{}, Suggestions: []Suggestion{}}
	if len(rows) > pageSize {
		rows = rows[:pageSize]
		out.Next = rows[pageSize-1].Cursor
	}
	group := map[string]int{}
	for _, row := range rows {
		if !validName(row.Name) || strings.ContainsAny(row.Name, ":/@") {
			row.Name = row.ID
		}
		if src, ok := v.source(row.Kind); ok && row.Summary != nil {
			product, err := src.decode([]byte(*row.Summary))
			if err != nil {
				return Inventory{}, err
			}
			row.Product = product
		}
		out.Resources = append(out.Resources, row.Resource)
		if row.Repository == "" {
			continue
		}
		url, err := sandbox.GitHubCloneURL(row.Repository)
		if err != nil {
			continue
		}
		repo := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(url, "https://github.com/"), ".git"))
		i, ok := group[repo]
		if !ok {
			i = len(out.Suggestions)
			group[repo] = i
			out.Suggestions = append(out.Suggestions, Suggestion{Repository: repo})
		}
		out.Suggestions[i].SandboxIDs = append(out.Suggestions[i].SandboxIDs, row.ID)
	}
	return out, nil
}

func validCursor(after string) bool {
	kind, id, ok := strings.Cut(after, "/")
	return ok && (kind == "sandbox" || kind == "service") && validID(id)
}
