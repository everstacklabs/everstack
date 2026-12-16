package projects

import (
	"context"
	"log/slog"
	"time"
)

// Bound each sweep. The project index locates the hundredth entry without
// sorting or scanning all the activity retained for a busy project.
func (s *Store) expireObservations() {
	if s == nil || s.DB == nil || len(s.Instances) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM hosting_request_minutes WHERE ctid IN (
 SELECT ctid FROM hosting_request_minutes WHERE minute<now()-interval '2 hours'
 ORDER BY minute LIMIT 32768 FOR UPDATE SKIP LOCKED)`); err != nil {
		slog.Warn("Hosting could not expire request minutes")
	}
	if _, err := s.DB.ExecContext(ctx, `WITH expired AS (
 SELECT old.id FROM hosting_projects p
 CROSS JOIN LATERAL (
   SELECT occurred_at,id FROM hosting_activity
   WHERE tenant_id=p.tenant_id AND project_id=p.id
   ORDER BY occurred_at DESC,id DESC LIMIT 1 OFFSET 99
 ) keep
 CROSS JOIN LATERAL (
   SELECT id FROM hosting_activity
   WHERE tenant_id=p.tenant_id AND project_id=p.id
     AND occurred_at < now()-interval '90 days'
     AND (occurred_at,id)<(keep.occurred_at,keep.id)
   ORDER BY occurred_at,id LIMIT 1024 FOR UPDATE SKIP LOCKED
 ) old LIMIT 4096
) DELETE FROM hosting_activity WHERE id IN (SELECT id FROM expired)`); err != nil {
		slog.Warn("Hosting could not expire activity")
	}
}
