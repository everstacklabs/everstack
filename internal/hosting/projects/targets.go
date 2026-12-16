package projects

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// Users manage their own keys. Removing another person's login affects
// every protected machine they could reach through a signed shell.
func (s *Store) CheckSSHKeyDelete(ctx context.Context, tenant string, key int64, user string) error {
	return s.checkTargets(ctx, tenant, true, `SELECT h.sandbox_id FROM hosting_placements h
 JOIN sandbox_instances m ON m.id=h.sandbox_id AND m.workspace_incarnation=h.incarnation
 WHERE h.tenant_id=$1 AND COALESCE(NULLIF(m.instance_id,''),m.tenant_id)=$1 AND
 EXISTS (SELECT 1 FROM user_ssh_keys WHERE tenant_id=$1 AND id=$2 AND
  ($3='' OR canonical_api_key_principal($1,user_id) IS DISTINCT FROM canonical_api_key_principal($1,$3)))`, key, user)
}

func (s *Store) CheckCheckpoint(ctx context.Context, tenant, checkpoint string, remove bool) error {
	return s.checkTargets(ctx, tenant, remove, `SELECT c.source_sandbox_id FROM sandbox_checkpoints c
 JOIN sandbox_instances m ON m.id=c.source_sandbox_id AND m.workspace_incarnation=c.source_incarnation
 WHERE c.tenant_id=$1 AND c.instance_id IN ('',$1) AND c.id=$2`, checkpoint)
}

// An automation record names both an origin and the session it runs against.
// Check both, including a session that has since moved to another machine.
const jobTargets = `) job
 CROSS JOIN LATERAL (
    SELECT job.sandbox_id AS id
    UNION SELECT s.id FROM sandbox_instances s WHERE s.session_id=job.session_id
       AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1 AND s.destroyed_at IS NULL
 ) m`

const cronTargets = `SELECT m.id FROM (
 SELECT sandbox_id,session_id FROM sandbox_crons WHERE tenant_id=$1 AND id=$2` + jobTargets
const webhookTargets = `SELECT m.id FROM (
 SELECT sandbox_id,session_id FROM sandbox_webhooks WHERE tenant_id=$1 AND id=$2` + jobTargets

func (s *Store) CheckCron(ctx context.Context, tenant string, id int64, remove bool) error {
	return s.checkTargets(ctx, tenant, remove, cronTargets, id)
}

func (s *Store) CheckWebhook(ctx context.Context, tenant string, id int64) error {
	return s.checkTargets(ctx, tenant, true, webhookTargets, id)
}

// New tasks allocate fresh machines. A start can also replay a request, and
// control can act on a running task. Check all recorded attempts in one read.
func (s *Store) CheckCoding(ctx context.Context, tenant, project, task, request string) error {
	return s.checkTargets(ctx, tenant, false, `SELECT attempt->>'SandboxID'
 FROM sandbox_coding_tasks t CROSS JOIN LATERAL
 jsonb_array_elements(NULLIF(t.transcript->'Attempts','null'::jsonb)) attempt
 WHERE t.tenant_id=$1 AND t.project_id=$2 AND
 (($3<>'' AND t.id=$3) OR ($4<>'' AND t.request_id=$4))
 AND attempt->>'SandboxID'<>''`, project, task, request)
}

func (s *Store) CheckAgent(ctx context.Context, tenant, id string, remove bool) error {
	// PostgreSQL accepts optional braces and a hyphen after any four
	// hex digits. The catalog queries bind the supplied text directly.
	if len(id) > 41 {
		return nil
	}
	agent, err := uuid.Parse(strings.ReplaceAll(strings.Trim(id, "{}"), "-", ""))
	if err != nil {
		return nil
	}
	owner, err := uuid.Parse(tenant)
	if err != nil {
		return nil
	}
	return s.checkTargets(ctx, tenant, remove, `SELECT m.id FROM (
 SELECT id,sandbox_id FROM agent_definitions WHERE tenant_id=$2 AND id=$3
 UNION ALL SELECT id,sandbox_id FROM troopers WHERE tenant_id=$2 AND id=$3
 ) a CROSS JOIN LATERAL (VALUES (a.sandbox_id),('wks_'||a.id),('sbx_trp-'||a.id)) m(id)`, owner, agent)
}
