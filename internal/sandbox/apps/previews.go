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

func (s *Service) claimPreview(ctx context.Context) (previewJob, error) {
	var j previewJob
	if s.Previews == nil || s.Dialer == nil || !s.Domain.TLSEnabled {
		return j, sql.ErrNoRows
	}
	tx, err := s.DB.BeginTxx(ctx, nil)
	if err != nil {
		return j, err
	}
	defer tx.Rollback()

	// No gateway holds a database connection while waiting on Chromium.
	// Uniqueness of both slot and tenant arbitrates simultaneous pollers.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sandbox_app_preview_leases WHERE expires_at<=now()`); err != nil {
		return j, err
	}
	var slot int
	err = tx.GetContext(ctx, &slot, `SELECT n FROM generate_series(1,2) n
 WHERE NOT EXISTS (SELECT 1 FROM sandbox_app_preview_leases WHERE slot=n) ORDER BY n LIMIT 1`)
	if err != nil {
		return j, err
	}
	err = tx.QueryRowContext(ctx, `SELECT a.tenant_id,a.sandbox_id,a.incarnation,r.id,a.label,
 s.id,s.workspace_run_id,a.port,a.health_path`+previewTargets+`
 WHERE `+previewEligible+` AND ($1::text='' OR a.tenant_id=$1)
 AND p.screenshot IS NULL AND (p.attempts IS NULL OR (p.attempts<3 AND p.retry_at<=now()))
 AND NOT EXISTS (SELECT 1 FROM sandbox_app_preview_leases b WHERE b.tenant_id=a.tenant_id)
 ORDER BY COALESCE(p.retry_at,r.live_at),r.id,t.position LIMIT 1
 FOR SHARE OF a,origin,r SKIP LOCKED`, s.CanaryTenant).Scan(&j.tenant, &j.machine, &j.incarnation, &j.release,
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
	return j, tx.Commit()
}

// Recheck the mapping after opening the tunnel, before sending any bytes.
// A reused machine id, a changed run or a replacement must never receive a
// request for its predecessor. No DNS resolution or host-port fallback.
func (s *Service) dialPreview(ctx context.Context, j previewJob) (net.Conn, error) {
	conn, err := s.Dialer.DialPort(ctx, j.target, j.port)
	if err != nil {
		return nil, err
	}
	var ok bool
	err = s.DB.GetContext(ctx, &ok, `SELECT EXISTS (SELECT 1 `+previewTargets+` WHERE `+previewEligible+`
 AND `+previewIdentity+` AND s.id=$5 AND s.workspace_run_id=$6 AND a.port=$7 AND a.label=$8)`,
		j.tenant, j.machine, j.incarnation, j.release, j.target, j.run, j.port, j.label)
	if err != nil || !ok {
		conn.Close()
		return nil, ErrChanged
	}
	return conn, nil
}

func (s *Service) finishPreview(ctx context.Context, j previewJob, screenshot, icon []byte) error {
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
		_, err = tx.ExecContext(ctx, `WITH current_release AS (
 SELECT r.id `+previewTargets+` WHERE `+previewEligible+` AND `+previewIdentity+`
 AND a.label=$5 AND a.port=$6 AND s.id=$7 AND s.workspace_run_id=$8
 FOR SHARE OF a,origin,s,r)
 UPDATE sandbox_app_previews p SET screenshot=$9,icon=$10 FROM current_release c
 WHERE p.release_id=c.id AND p.tenant_id=$1 AND p.sandbox_id=$2 AND p.incarnation=$3 AND p.screenshot IS NULL`,
			j.tenant, j.machine, j.incarnation, j.release, j.label, j.port, j.target, j.run, screenshot, icon)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) capturePreview(ctx context.Context, j previewJob) ([]byte, []byte, error) {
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
