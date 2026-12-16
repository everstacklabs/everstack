package projects

import (
	"context"
	"errors"
	"strconv"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

var ErrControlPort = errors.New("Production apps can't use browser or desktop control ports.")
var ErrTailnet = errors.New("Disconnect Tailscale from this machine first.")

// The origin is locked and a pending release was ruled out by lockResource.
// Include standby peers, but never follow an old target into a new workspace.
func placementPool(ctx context.Context, tx *sqlx.Tx, tenant, origin, incarnation string) ([]string, error) {
	var pool []struct {
		ID       string
		Enrolled bool
	}
	err := tx.SelectContext(ctx, &pool, `WITH pool(id,incarnation) AS (
 SELECT $2::text,$3::text
 UNION SELECT t.sandbox_id,t.incarnation FROM sandbox_apps a
 JOIN sandbox_app_targets t ON t.release_id=a.active_release
 WHERE a.tenant_id=$1 AND a.sandbox_id=$2 AND a.incarnation=$3
)
SELECT s.id, COALESCE(s.config->>'tailscale_enrolled','')='true'
 OR COALESCE(s.config->>'tailscale_auth_key','')<>''
 OR COALESCE(s.config#>>'{env_vars,EVS_SEALED_TAILNET_KEY}','')<>''
 OR COALESCE(s.config#>>'{env_vars,SANDBOX_TAILSCALE_AUTH_KEY}','')<>'' AS enrolled
FROM pool p JOIN sandbox_instances s ON s.id=p.id AND s.workspace_incarnation=p.incarnation
WHERE COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
ORDER BY s.id LIMIT 9 FOR UPDATE OF s NOWAIT`, tenant, origin, incarnation)
	if err != nil {
		return nil, err
	}
	if len(pool) == 0 || len(pool) > 8 {
		return nil, ErrBusy
	}
	ids := make([]string, 0, len(pool))
	for _, m := range pool {
		if m.Enrolled {
			return nil, ErrTailnet
		}
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// App routes bypass the interactive gateway. Reserve the standard listeners
// even if a desktop or browser will only be enabled after publication.
func (s *Store) checkControlPort(ctx context.Context, db sqlx.QueryerContext, tenant string, pool []string, port int) error {
	if s.For(tenant) == nil || port == 0 {
		return nil
	}
	if port == 6080 || port == 9222 {
		return ErrControlPort
	}
	var control bool
	err := sqlx.GetContext(ctx, db, &control, `SELECT EXISTS (
 SELECT 1 FROM sandbox_instances WHERE COALESCE(NULLIF(instance_id,''),tenant_id)=$1
 AND id=ANY($2::text[]) AND $3::text IN (config#>>'{browser_sidecar,stream_port}', config#>>'{browser_sidecar,cdp_port}'))`, tenant, pq.Array(pool), strconv.Itoa(port))
	if err != nil {
		return err
	}
	if control {
		return ErrControlPort
	}
	if s.LiveControlPort != nil {
		for _, id := range pool {
			live, err := s.LiveControlPort(tenant, id, port)
			if err != nil {
				return err
			}
			if live {
				return ErrControlPort
			}
		}
	}
	return nil
}
