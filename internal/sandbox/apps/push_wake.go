package apps

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	"github.com/lib/pq"
)

// WakePush runs after keyed HMAC verification. It cannot create a source,
// run or release. Nothing in the payload supplies an instance or a commit.
func (s *Service) WakePush(parent context.Context, ref github.PushRef, delivery string) {
	if s == nil || s.Push == nil || s.Projects == nil || parent.Err() != nil {
		return
	}
	// Start with no webhook, login, tenant header or retained organization
	// policy. The sole identity comes from the unique allowlisted binding.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stop := context.AfterFunc(parent, cancel)
	defer stop()
	ids := s.Projects.Instances.IDs()
	if s.CanaryTenant != "" {
		if !s.PushEnabled(s.CanaryTenant) {
			return
		}
		ids = []string{s.CanaryTenant}
	}
	var tenant, id, org string
	err := s.DB.QueryRowxContext(ctx, `SELECT tenant_id,source_id,organization_id FROM hosting_push_sources
 WHERE tenant_id=ANY($1::text[]) AND github_tenant_key=$2 AND app_id=$3 AND installation_id=$4 AND repository_id=$5 AND branch=$6
 AND next_check_at>GREATEST(now(),last_check_at+interval '5 seconds')`,
		pq.Array(ids), ref.TenantKey, ref.AppID, ref.InstallationID, ref.RepositoryID, ref.Branch).Scan(&tenant, &id, &org)
	if err != nil {
		return
	}
	q, err := s.pushPolicy(ctx, tenant)
	if err != nil || q.Organization != org {
		return
	}
	// A missed write, a duplicate delivery or a large body is healed by the sweep.
	_, _ = s.DB.ExecContext(ctx, `UPDATE hosting_push_sources s SET
 next_check_at=GREATEST(now(),last_check_at+interval '5 seconds'),delivery_id=$3
 WHERE tenant_id=$1 AND source_id=$2 AND next_check_at>GREATEST(now(),last_check_at+interval '5 seconds')
 AND EXISTS (SELECT 1 FROM hosting_push_rules r WHERE r.tenant_id=$1 AND r.source_id=s.source_id AND r.enabled)`, tenant, id, delivery)
}
