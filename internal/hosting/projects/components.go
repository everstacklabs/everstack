package projects

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// ComponentScope is resolved by the caller. Environment narrows product
// placements. Machine and database definitions belong to the project, even
// without a placement (for example after a definition-only restore).
type ComponentScope struct {
	Tenant, Project, Environment string
}

// ComponentDefinition is an internal grouping record, not a list of visible
// resources. Readers must validate the resource and filter by permission
// before projecting a definition into an API result.
type ComponentDefinition struct {
	Project              string `db:"project_id"`
	Environment          string `db:"environment_id"`
	ID, Slug, Name, Kind string
}

const legacyDefinitions = `
 SELECT tenant_id,project_id,NULL::text AS environment_id,id,slug,name,kind,
        NULL::uuid AS resource_id,NULL::timestamptz AS resource_created_at,NULL::uuid AS placement_id
 FROM hosting_components`

// Use this same union for internal inventory, slot reservations and the
// visible map and directory. Never drop hidden or missing items from capacity.
const componentDefinitions = legacyDefinitions + `
 UNION ALL
 SELECT tenant_id,project_id,environment_id,component_id,slug,name,kind,
        resource_id,resource_created_at,placement_id
 FROM hosting_product_placements`

func ComponentsTx(ctx context.Context, tx *sqlx.Tx, scope ComponentScope) ([]ComponentDefinition, error) {
	if tx == nil || !validID(scope.Tenant) || scope.Project != "" && !validID(scope.Project) ||
		scope.Environment != "" && (scope.Project == "" || !validID(scope.Environment)) {
		return nil, ErrInvalid
	}
	var rows []ComponentDefinition
	err := tx.SelectContext(ctx, &rows, `SELECT project_id,COALESCE(environment_id,'') AS environment_id,id,slug,name,kind
 FROM (`+componentDefinitions+`) c
 WHERE tenant_id=$1 AND ($2='' OR project_id=$2)
 AND ($3='' OR ((environment_id IS NULL OR environment_id=$3)
 AND EXISTS (SELECT 1 FROM hosting_environments WHERE tenant_id=$1 AND project_id=$2 AND id=$3)))
 ORDER BY slug,id`, scope.Tenant, scope.Project, scope.Environment)
	return rows, storeError(err)
}

// ClaimComponentTx checks a new definition under the caller's exclusive
// grouping lock. Insert in this same READ COMMITTED transaction. IDs share
// the instance namespace, whereas slug and capacity are project-wide.
func ClaimComponentTx(ctx context.Context, tx *sqlx.Tx, scope ComponentScope, slug, id string) error {
	if tx == nil || !validID(scope.Tenant) || !validID(scope.Project) ||
		scope.Environment != "" && !validID(scope.Environment) || !validID(id) || !validSlug.MatchString(slug) {
		return ErrInvalid
	}
	// A rolling upgrade can still be on the original project schema. Only
	// legacy writers can run there. A partial schema or query failure must
	// never silently bypass the cross-kind check.
	var legacy bool
	if err := tx.GetContext(ctx, &legacy, `SELECT to_regclass('hosting_product_placements') IS NULL
 AND to_regclass('hosting_buckets') IS NULL`); err != nil {
		return storeError(err)
	}
	definitions := componentDefinitions
	if legacy {
		definitions = legacyDefinitions
	}
	var exists, collision bool
	var count int
	err := tx.QueryRowContext(ctx, `WITH slots AS NOT MATERIALIZED (`+definitions+`)
 SELECT EXISTS (SELECT 1 FROM hosting_projects p WHERE p.tenant_id=$1 AND p.id=$2 AND
   ($3='' OR EXISTS (SELECT 1 FROM hosting_environments e WHERE e.tenant_id=$1 AND e.project_id=$2 AND e.id=$3))),
 EXISTS (SELECT 1 FROM slots WHERE tenant_id=$1 AND id=$4)
 OR EXISTS (SELECT 1 FROM slots WHERE tenant_id=$1 AND project_id=$2 AND slug=$5),
 (SELECT count(*) FROM slots WHERE tenant_id=$1 AND project_id=$2)`,
		scope.Tenant, scope.Project, scope.Environment, id, slug).Scan(&exists, &collision, &count)
	switch {
	case err != nil:
		return storeError(err)
	case !exists:
		return ErrNotFound
	case collision:
		return ErrConflict
	case count >= componentLimit:
		return ErrLimit
	}
	return nil
}
