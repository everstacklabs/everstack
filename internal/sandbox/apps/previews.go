package apps

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"time"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/sandbox/previewurl"
)

// PreviewBrowser renders the canonical signed-out origin. Its only source
// of network data is a connection to that release's public guest port.
type PreviewBrowser interface {
	CapturePreview(ctx context.Context, origin, healthPath string, dial func(context.Context) (net.Conn, error)) (screenshot, icon []byte, err error)
}

// Preview describes only the active release. Neither the public URL nor
// any guest-provided address is a source of dashboard image requests.
type Preview struct {
	ReleaseID string `json:"release_id"`
	Ready     bool   `json:"ready"`
	Icon      bool   `json:"icon"`
}

type previewJob struct {
	tenant, machine, incarnation, release, label string
	target, run, healthPath, lease               string
	port                                         int
}

// The release's live transition is the durable enqueue, for both managed
// releases and running ports. A gateway can disappear immediately after
// that commit. Unmaterialized work is still discoverable on restart.
const previewTargets = publicTargets + `
 JOIN sandbox_app_releases r ON r.app_label=a.label AND r.id=COALESCE(a.active_release,a.port_release)
 LEFT JOIN sandbox_app_previews p ON p.release_id=r.id AND p.tenant_id=a.tenant_id
     AND p.sandbox_id=a.sandbox_id AND p.incarnation=a.incarnation`

const previewEligible = publicTargetReady + `
 AND r.state='live' AND r.live_at IS NOT NULL AND origin.destroyed_at IS NULL
 AND origin.lifecycle_state NOT IN ('terminating','terminated') AND s.destroyed_at IS NULL
 AND NOT COALESCE((r.spec->>'worker')='true',false)`

const previewIdentity = `a.tenant_id=$1 AND a.sandbox_id=$2 AND a.incarnation=$3 AND r.id=$4`

const previewRead = previewTargets + ` WHERE ` + previewEligible + `
 AND a.tenant_id=$1 AND a.sandbox_id=$2 AND r.id=$3`

func (s *Service) canReadPreview(ctx context.Context, tenant string) bool {
	return s != nil && s.Previews != nil && s.Dialer != nil && s.Domain.TLSEnabled && s.Projects.EnabledFor(tenant) &&
		(s.CanaryTenant == "" || s.CanaryTenant == tenant) && releaseLogsAllowed(ctx, tenant)
}

// PreviewStatus is optional on dashboard reads only. A failed query, an
// exhausted job or a rolling migration cannot fail a release or its status.
func (s *Service) PreviewStatus(ctx context.Context, tenant, id string, d Deployment) *Preview {
	if !s.canReadPreview(ctx, tenant) || !d.Published || d.Worker || d.Active == "" || d.Healthy == nil || !*d.Healthy {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var info Preview
	err := s.DB.QueryRowContext(ctx, `SELECT r.id,p.screenshot IS NOT NULL,p.icon IS NOT NULL `+previewRead+`
 AND (p.screenshot IS NOT NULL OR p.attempts IS NULL OR p.attempts<3 OR
     EXISTS (SELECT 1 FROM sandbox_app_preview_leases l WHERE l.tenant_id=a.tenant_id AND l.expires_at>now()))
 LIMIT 1`, tenant, id, d.Active).Scan(&info.ReleaseID, &info.Ready, &info.Icon)
	if err != nil {
		return nil
	}
	return &info
}

// PreviewImage rechecks the route and current machine incarnation on
// every read, including reads racing an unpublish or a new release.
func (s *Service) PreviewImage(ctx context.Context, tenant, id, release string, icon bool) []byte {
	if !s.canReadPreview(ctx, tenant) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var data []byte
	err := s.DB.QueryRowContext(ctx, `SELECT CASE WHEN $4 THEN p.icon ELSE p.screenshot END `+previewRead+`
 AND p.screenshot IS NOT NULL LIMIT 1`, tenant, id, release, icon).Scan(&data)
	if err != nil {
		return nil
	}
	return data
}

func (s *Service) claimPreview(ctx context.Context) (previewJob, error) {
	var j previewJob
	if s.Previews == nil || s.Dialer == nil || !s.Domain.TLSEnabled || s.Projects == nil || len(s.Projects.Instances) == 0 {
		return j, sql.ErrNoRows
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return j, err
	}
	defer tx.Rollback()

	// No gateway holds a database connection while waiting on Chromium.
	// Serialize only short admissions so simultaneous pollers can fill both
	// slots in one pass. Releases never take this lock. Unique constraints
	// also enforce both limits independently of the poller.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext('sandbox_app_preview_leases'))`); err != nil {
		return j, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sandbox_app_preview_leases WHERE expires_at<=now()`); err != nil {
		return j, err
	}
	var slot int
	err = tx.GetContext(ctx, &slot, `SELECT n FROM generate_series(1,2) n
 WHERE NOT EXISTS (SELECT 1 FROM sandbox_app_preview_leases WHERE slot=n) ORDER BY n LIMIT 1`)
	if err != nil {
		return j, err
	}
	// Give tenants without a prior claim the first turn, then rotate by
	// latest claim, failed or not, before comparing job ages.
	err = tx.QueryRowContext(ctx, `SELECT a.tenant_id,a.sandbox_id,a.incarnation,r.id,a.label,
 s.id,s.workspace_run_id,a.port,a.health_path`+previewTargets+`
 WHERE `+previewEligible+` AND ($1::text='' OR a.tenant_id=$1) AND a.tenant_id=ANY($2::text[])
 AND p.screenshot IS NULL AND (p.attempts IS NULL OR (p.attempts<3 AND p.retry_at<=now()))
 AND NOT EXISTS (SELECT 1 FROM sandbox_app_preview_leases b WHERE b.tenant_id=a.tenant_id)
 ORDER BY (SELECT claimed_at FROM sandbox_app_preview_turns h WHERE h.tenant_id=a.tenant_id) NULLS FIRST,
          COALESCE(p.retry_at,r.live_at),r.id,t.position LIMIT 1
 FOR SHARE OF a,origin,r SKIP LOCKED`, s.CanaryTenant, s.hostingInstances()).Scan(&j.tenant, &j.machine, &j.incarnation, &j.release,
		&j.label, &j.target, &j.run, &j.port, &j.healthPath)
	if err != nil {
		return j, err
	}
	// The slot outlasts the 35s operation and the 45s pod deadline even
	// if the gateway crashes just before it could delete a newly created pod.
	err = tx.GetContext(ctx, &j.lease, `INSERT INTO sandbox_app_preview_leases(slot,tenant_id,lease_id,expires_at)
 VALUES($1,$2,$3,now()+interval '90 seconds') ON CONFLICT DO NOTHING RETURNING lease_id::text`, slot, j.tenant, uuid.NewString())
	if err != nil {
		return j, err
	}
	var attempt int
	err = tx.GetContext(ctx, &attempt, `INSERT INTO sandbox_app_previews AS p
 (tenant_id,sandbox_id,incarnation,release_id,attempts,retry_at)
 VALUES($1,$2,$3,$4,1,now()+interval '90 seconds')
 ON CONFLICT (tenant_id,sandbox_id,incarnation,release_id) DO UPDATE
 SET attempts=p.attempts+1,retry_at=now()+interval '90 seconds'
 WHERE p.attempts<3 AND p.screenshot IS NULL AND p.retry_at<=now() RETURNING attempts`,
		j.tenant, j.machine, j.incarnation, j.release)
	if err != nil {
		return j, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sandbox_app_preview_turns(tenant_id,claimed_at) VALUES($1,clock_timestamp())
 ON CONFLICT (tenant_id) DO UPDATE SET claimed_at=excluded.claimed_at`, j.tenant); err != nil {
		return j, err
	}
	return j, tx.Commit()
}

// Recheck the mapping after opening the tunnel, before sending any bytes.
// A reused machine id, a changed run or a replacement must never receive a
// request for its predecessor. No DNS resolution or host-port fallback.
func (s *Service) dialPreview(ctx context.Context, j previewJob) (net.Conn, error) {
	if !s.Projects.EnabledFor(j.tenant) {
		return nil, ErrChanged
	}
	conn, err := s.Dialer.DialPort(ctx, j.target, j.port)
	if err != nil {
		return nil, err
	}
	var ok bool
	err = s.DB.GetContext(ctx, &ok, `SELECT EXISTS (SELECT 1 `+previewTargets+` WHERE `+previewEligible+`
 AND `+previewIdentity+` AND s.id=$5 AND s.workspace_run_id=$6 AND a.port=$7 AND a.label=$8
 AND EXISTS (SELECT 1 FROM sandbox_app_preview_leases WHERE tenant_id=$1 AND lease_id=$9 AND expires_at>clock_timestamp()))`,
		j.tenant, j.machine, j.incarnation, j.release, j.target, j.run, j.port, j.label, j.lease)
	if err != nil || !ok {
		conn.Close()
		return nil, ErrChanged
	}
	return conn, nil
}

func (s *Service) finishPreview(ctx context.Context, j previewJob, screenshot, icon []byte) error {
	if !s.Projects.EnabledFor(j.tenant) {
		return ErrChanged
	}
	if len(screenshot) > 0 && !releaseLogsAllowed(ctx, j.tenant) {
		screenshot, icon = nil, nil
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// The unguessable lease fences a late result from a dead replica.
	result, err := tx.ExecContext(ctx, `DELETE FROM sandbox_app_preview_leases
 WHERE tenant_id=$1 AND lease_id=$2 AND expires_at>clock_timestamp()`, j.tenant, j.lease)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return nil
	}
	if len(screenshot) > 0 {
		// Hold the same route and machine rows until commit. Unpublish
		// and deletion then either win first or remove the committed bytes.
		// Use RETURNING to prune only after a successful, current write.
		// Removing the entire old row makes that release eligible again
		// if a rollback later restores the same pointer.
		_, err = tx.ExecContext(ctx, `WITH current_release AS (
 SELECT r.id,a.active_release,a.port_release `+previewTargets+` WHERE `+previewEligible+` AND `+previewIdentity+`
 AND a.label=$5 AND a.port=$6 AND s.id=$7 AND s.workspace_run_id=$8
 FOR SHARE OF a,origin,s,r), stored AS (
 UPDATE sandbox_app_previews p SET screenshot=$9,icon=$10 FROM current_release c
 WHERE p.release_id=c.id AND p.tenant_id=$1 AND p.sandbox_id=$2 AND p.incarnation=$3 AND p.screenshot IS NULL
 RETURNING c.active_release,c.port_release)
 DELETE FROM sandbox_app_previews p USING stored
 WHERE p.tenant_id=$1 AND p.sandbox_id=$2 AND p.incarnation=$3
 AND p.release_id IS DISTINCT FROM stored.active_release AND p.release_id IS DISTINCT FROM stored.port_release`,
			j.tenant, j.machine, j.incarnation, j.release, j.label, j.port, j.target, j.run, screenshot, icon)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) capturePreview(ctx context.Context, j previewJob) ([]byte, []byte, error) {
	if !s.Projects.EnabledFor(j.tenant) || !LabelPattern.MatchString(j.label) || !releaseLogsAllowed(ctx, j.tenant) || s.Runtime.RequireSandboxBilling(j.tenant) != nil {
		return nil, nil, ErrUnavailable
	}
	origin := previewurl.SubdomainURL(s.Domain, j.label)
	return s.Previews.CapturePreview(ctx, origin, j.healthPath, func(ctx context.Context) (net.Conn, error) {
		return s.dialPreview(ctx, j)
	})
}

func (s *Service) runPreviews(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		claimCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		j, err := s.claimPreview(claimCtx)
		cancel()
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
				slog.Warn("app preview queue unavailable")
			}
			continue
		}
		renderCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		shot, icon, err := s.capturePreview(renderCtx, j)
		cancel()
		if err != nil {
			// Neither a browser error nor an HTTP error is safe to log.
			shot, icon = nil, nil
		}
		finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		if err := s.finishPreview(finishCtx, j, shot, icon); err != nil {
			slog.Warn("app preview result unavailable")
		}
		cancel()
	}
}
