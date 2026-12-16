package apps

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
)

// Keep health checks independent of checkout/build leases. A healthy release
// must keep serving even if a replacement takes several minutes to build.
func (s *Service) monitor(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	slots := make(chan struct{}, 32)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		for len(slots) < cap(slots) {
			probe, err := s.nextProbe(ctx)
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
					logError("schedule probe", err)
				}
				break
			}
			slots <- struct{}{}
			go func() { defer func() { <-slots }(); probe() }()
		}
	}
}

func (s *Service) nextProbe(ctx context.Context) (func(), error) {
	var tenant, id, key, run, label string
	var d Deployment
	err := s.DB.QueryRowContext(ctx, `WITH due AS (
 SELECT t.sandbox_id,a.tenant_id,a.label,a.port,a.health_path FROM sandbox_app_targets t
 JOIN sandbox_apps a ON a.active_release=t.release_id AND a.published
 JOIN sandbox_instances s ON s.id=t.sandbox_id AND s.workspace_incarnation=t.incarnation AND s.workspace_run_id=t.run_id
 JOIN sandbox_instances origin ON origin.id=a.sandbox_id AND origin.workspace_incarnation=a.incarnation AND origin.desired_state='running'
 WHERE a.tenant_id=`+owner+` AND `+live+` AND `+eligibleTarget+` AND t.wanted AND t.ready_until IS NOT NULL
 AND ($1::text='' OR a.tenant_id=$1) AND t.ready_until<now()+interval '45 seconds' AND t.next_probe<=now()
 AND (a.label NOT LIKE 'worker-%' OR a.tenant_id=ANY($2::text[]))
 ORDER BY t.next_probe LIMIT 1 FOR UPDATE OF t SKIP LOCKED)
 UPDATE sandbox_app_targets t SET next_probe=now()+interval '10 seconds'
 FROM due WHERE t.sandbox_id=due.sandbox_id RETURNING t.sandbox_id,t.release_id,t.run_id,due.tenant_id,due.label,due.port,due.health_path`, s.CanaryTenant, s.hostingInstances()).Scan(&id, &key, &run, &tenant, &label, &d.Port, &d.HealthPath)
	if err != nil {
		return nil, err
	}
	d.Worker = strings.HasPrefix(label, workerPrefix)
	if !d.Worker {
		d.URL = previewurl.SubdomainURL(s.Domain, label)
	}
	return func() {
		started := time.Now()
		healthy := s.Runtime.RequireSandboxBilling(tenant) == nil &&
			(d.Worker || s.probe(ctx, id, d) == nil) && s.unitActive(ctx, tenant, id, key)
		result, err := s.DB.ExecContext(ctx, `UPDATE sandbox_app_targets SET
    ready_until=CASE WHEN $1 THEN now()+interval '60 seconds' END,
    detail=CASE WHEN $1 THEN 'Healthy' ELSE 'Health check failed' END
    WHERE sandbox_id=$2 AND release_id=$3 AND run_id=$4 AND wanted AND ready_until IS NOT NULL`, healthy, id, key, run)
		if err != nil && ctx.Err() == nil {
			logError("record probe", err)
		}
		if err == nil && !healthy && s.Projects.For(tenant) != nil {
			if n, _ := result.RowsAffected(); n == 1 {
				s.Projects.HealthFailed(ctx, tenant, label, key, started)
			}
		}
	}, nil
}

func (s *Service) unitActive(ctx context.Context, tenant, id, key string) bool {
	result, err := s.Runtime.ObserveExec(ctx, tenant, id, sandbox.ExecRequest{
		Command: []string{"systemctl", "is-active", "--quiet", "evs-release-" + key + ".service"},
		WorkDir: "/workspace", Timeout: 5 * time.Second, MaxOutputBytes: 8192,
	})
	return err == nil && result != nil && result.ExitCode == 0 && !result.TimedOut
}

func (s *Service) releaseHealthy(ctx context.Context, j job, id string) bool {
	return (j.Config.Worker || s.ready(ctx, j, id)) && s.unitActive(ctx, j.Tenant, id, j.Key)
}

const releaseRestartDelay = 3 * time.Second

// Type=exec only confirms execve succeeded. Require a worker to stay active
// across a settling period before promotion or adoption. Fail closed if a
// slow observation leaves enough time to miss a complete restart.
func (s *Service) workerReady(ctx context.Context, tenant, id, key string) bool {
	var previous time.Time
	for i := 0; i < 3; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(time.Second):
			}
		}
		started := time.Now()
		if !s.unitActive(ctx, tenant, id, key) || (!previous.IsZero() && time.Since(previous) >= releaseRestartDelay) {
			return false
		}
		previous = started
	}
	return true
}
