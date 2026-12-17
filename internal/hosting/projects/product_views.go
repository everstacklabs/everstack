package projects

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// productView is what an opt-in dashboard read may show beyond the legacy
// kinds: buckets of one private cell and the native kinds readable by the
// caller. The zero value is the legacy read.
type productView struct {
	cell    string
	sources []productSource
}

func (v productView) on() bool { return v.cell != "" || len(v.sources) > 0 }

func (v productView) kinds() []string {
	kinds := make([]string, 0, len(v.sources))
	for _, s := range v.sources {
		kinds = append(kinds, s.kind)
	}
	return kinds
}

func (v productView) source(kind string) (productSource, bool) {
	for _, s := range v.sources {
		if s.kind == kind {
			return s, true
		}
	}
	return productSource{}, false
}

// view accepts a bucket cell only after the dashboard's own custody check
// and native kinds only from this store's authorization for this instance.
func (s *Store) view(ctx context.Context, tenant, cell string, a ProductAccess) (productView, error) {
	if s.For(tenant) == nil {
		return productView{}, ErrNotFound
	}
	if cell == "" && !a.Any() {
		return productView{}, ErrForbidden
	}
	if cell != "" {
		if err := s.checkBucketView(ctx, tenant, cell); err != nil {
			return productView{}, err
		}
	}
	if a.Any() && (s.Products == nil || a.products != s.Products || a.instance != tenant) {
		return productView{}, ErrForbidden
	}
	return productView{cell: cell, sources: a.sources}, nil
}

// EnvironmentWithProducts is the include=products map. cell is empty when
// the caller has no bucket view. Without both it is refused.
func (s *Store) EnvironmentWithProducts(ctx context.Context, tenant, project, environment, cell string, a ProductAccess) (Environment, error) {
	v, err := s.view(ctx, tenant, cell, a)
	if err != nil {
		return Environment{}, err
	}
	return s.environment(ctx, tenant, project, environment, v)
}

func (s *Store) DirectoryWithProducts(ctx context.Context, tenant, after, cell string, a ProductAccess) (DirectoryPage, error) {
	v, err := s.view(ctx, tenant, cell, a)
	if err != nil {
		return DirectoryPage{}, err
	}
	return s.directory(ctx, tenant, after, v)
}

// UnplacedWithProducts adds every readable native product without a
// grouping to the legacy inventory page. Buckets are never unplaced.
func (s *Store) UnplacedWithProducts(ctx context.Context, tenant, after string, a ProductAccess) (Inventory, error) {
	v, err := s.view(ctx, tenant, "", a)
	if err != nil {
		return Inventory{}, err
	}
	if len(v.sources) == 0 {
		return s.Unplaced(ctx, tenant, after)
	}
	if !validID(tenant) || after != "" && !validCursor(after) && !v.productCursor(after) {
		return Inventory{}, ErrInvalid
	}
	query := `SELECT legacy.*,NULL::text AS summary FROM (` + inventorySQL + `) legacy`
	for _, src := range v.sources {
		// kind is one of the fixed productKinds, never request data.
		query += `
 UNION ALL
 SELECT '` + src.kind + `/'||r.id::text,r.id::text,r.name,'` + src.kind + `',r.status,'',r.summary::text
 FROM (` + src.rows + `) r WHERE NOT EXISTS (SELECT 1 FROM hosting_product_placements p
  WHERE p.tenant_id=$1 AND p.kind='` + src.kind + `' AND p.resource_id=r.id)`
	}
	query = `SELECT * FROM (` + query + `) inventory WHERE cursor>$2 ORDER BY cursor LIMIT $3`
	return s.unplaced(ctx, tenant, after, query, v)
}

func (v productView) productCursor(after string) bool {
	kind, id, ok := strings.Cut(after, "/")
	_, readable := v.source(kind)
	return ok && readable && productUUID(id)
}

// loadProducts projects each native placement in the same snapshot as the
// map. A placement whose live row is gone, or is a replacement with the
// same ID, is shown as missing without any product identity.
func loadProducts(ctx context.Context, tx *sqlx.Tx, tenant string, v productView, env *Environment) error {
	placements := make(map[string][]string)
	for i := range env.Components {
		c := &env.Components[i]
		if !slices.Contains(productKinds[:], c.Kind) || c.PlacementID == "" {
			continue
		}
		// The map's own SQL only knows that a resource ID was recorded.
		c.ProductID, c.BucketID, c.Placement = "", "", "missing"
		if _, ok := v.source(c.Kind); ok {
			placements[c.Kind] = append(placements[c.Kind], c.PlacementID)
		}
	}
	for kind, ids := range placements {
		src, _ := v.source(kind)
		var rows []struct {
			Placement string `db:"placement_id"`
			ID        string `db:"id"`
			Summary   []byte `db:"summary"`
		}
		err := tx.SelectContext(ctx, &rows, `SELECT p.placement_id::text,r.id::text,r.summary
 FROM hosting_product_placements p JOIN (`+src.rows+`) r ON r.id=p.resource_id AND r.created_at=p.resource_created_at
 WHERE p.tenant_id=$1 AND p.project_id=$2 AND p.environment_id=$3 AND p.kind=$4 AND p.placement_id=ANY($5::uuid[])`,
			tenant, env.Project.ID, env.ID, kind, pq.Array(ids))
		if err != nil {
			return err
		}
		live := make(map[string]int, len(rows))
		for i, r := range rows {
			live[r.Placement] = i
		}
		for i := range env.Components {
			c := &env.Components[i]
			j, ok := live[c.PlacementID]
			if c.Kind != kind || !ok {
				continue
			}
			product, err := src.decode(rows[j].Summary)
			if err != nil {
				return err
			}
			c.ProductID, c.Product, c.Placement = rows[j].ID, product, "placed"
		}
	}
	return nil
}

// productActivity shows only grouping events of readable native kinds.
// Bucket history keeps its own cell rule.
func (v productView) activity(args *[]any) string {
	if !v.on() {
		return ""
	}
	arg := func(value any) string {
		*args = append(*args, value)
		return "$" + strconv.Itoa(len(*args))
	}
	var clauses []string
	if v.cell != "" {
		clauses = append(clauses, strings.ReplaceAll(visibleBucketActivity, "$5", arg(v.cell)))
	}
	if len(v.sources) > 0 {
		clauses = append(clauses, `(x.resource_kind=ANY(`+arg(pq.Array(v.kinds()))+`::text[]) AND x.resource_kind<>'bucket'
 AND x.action IN ('resource_added','resource_removed')
 AND x.sandbox_id IS NULL AND x.service_id IS NULL AND x.release_id IS NULL AND x.variable_name IS NULL)`)
	}
	return " OR " + strings.Join(clauses, " OR ")
}

// Directory targets are live only for the exact recorded incarnation. The
// lookup is by primary key, so compare the tenant as text: a legacy instance
// ID that is not a UUID must not fail the whole page.
var liveProduct = `(c.kind='bucket' OR c.kind='site' AND EXISTS (
 SELECT 1 FROM sites s WHERE ` + strings.Replace(eligibleSite, `s.tenant_id=$1::text::uuid`, `s.tenant_id::text=$1`, 1) + `
 AND s.id=c.resource_id AND s.created_at=c.resource_created_at))`
