package apps

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
)

func (s *Service) publishRunningPort(ctx context.Context, tenant, id, incarnation, run string, d Deployment, createdBy string) (Deployment, error) {
	if d.Worker || !LabelPattern.MatchString(d.Label) {
		return Deployment{}, ErrMode
	}
	started := time.Now()
	probeErr := s.probe(ctx, id, d)
	detail := ""
	if probeErr != nil {
		detail = probeErr.Error()
	}
	raw, err := json.Marshal(spec{Port: d.Port, Health: d.HealthPath})
	if err != nil {
		return Deployment{}, err
	}
	release := uuid.NewString()
	publish := &projects.Publish{Port: d.Port}
	tx, err := s.beginWrite(ctx, tenant, id, publish, false)
	if err != nil {
		return Deployment{}, err
	}
	defer tx.Rollback()
	// Record the readiness result in the same transaction as the revision
	// check and route update. A failed candidate preserves the former route.
	err = tx.QueryRowContext(ctx, `
 WITH running AS (
    SELECT s.id,a.port_release FROM sandbox_instances s JOIN sandbox_apps a ON `+sameApp+`
    WHERE s.id=$1 AND `+owner+`=$2 AND s.workspace_incarnation=$3 AND s.workspace_run_id=$4 AND `+live+`
    AND a.label=$5 AND a.revision=$9 AND a.active_release IS NULL AND a.pending_release IS NULL
    AND NOT EXISTS(SELECT 1 FROM sandbox_app_targets t WHERE t.sandbox_id=s.id)
    FOR UPDATE OF s,a
 ), promoted AS (
    UPDATE sandbox_apps a SET
      run_id=CASE WHEN $10 THEN $4 ELSE a.run_id END,
      port=CASE WHEN $10 THEN $6 ELSE a.port END,
      health_path=CASE WHEN $10 THEN $7 ELSE a.health_path END,
      keep_running=CASE WHEN $10 THEN $8 ELSE a.keep_running END,
      published=$10 OR a.published,
      port_release=CASE WHEN $10 THEN $11 ELSE a.port_release END,
      revision=CASE WHEN $10 THEN a.revision+1 ELSE a.revision END,updated_at=now()
    FROM running WHERE a.sandbox_id=running.id RETURNING a.revision,running.port_release
 ), retired AS (
    UPDATE sandbox_app_releases r SET state='retired' FROM promoted p
    WHERE $10 AND r.id=p.port_release
 ), recorded AS (
    INSERT INTO sandbox_app_releases(id,app_label,spec,state,detail,created_by,created_at,started_at,readiness_at,finished_at,live_at)
    SELECT $11,$5,$12,CASE WHEN $10 THEN 'live' ELSE 'failed' END,$13,$14,$15,$15,$15,now(),CASE WHEN $10 THEN now() END
    FROM promoted
 )
 SELECT revision FROM promoted`, id, tenant, incarnation, run, d.Label, d.Port, d.HealthPath, d.KeepRunning, d.Revision,
		probeErr == nil, release, string(raw), detail, createdBy, started).Scan(&d.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, ErrChanged
	}
	if err != nil {
		return Deployment{}, err
	}
	if probeErr == nil {
		if err := s.Projects.ReleaseServed(ctx, tx, tenant, d.Label, release, publish.ActivityActor); err != nil {
			return Deployment{}, err
		}
	}
	if err := pruneReleaseHistory(ctx, tx, tenant, id, d.Label); err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(); err != nil {
		return Deployment{}, err
	}
	if probeErr != nil {
		s.Projects.ReleaseFailed(ctx, tenant, d.Label, release, started)
		return Deployment{}, probeErr
	}
	published, err := s.Status(ctx, tenant, id)
	if err == nil && published.Active == release {
		published.setActiveHealth(true)
	}
	return published, err
}
