package scopes

import (
	"context"
	"time"
)

// visitGap separates two visits. Opening Deployments again within it only
// moves seen_at, so "since your last visit" stays put while someone works.
const visitGap = 30 * time.Minute

// Visit records that person opened Deployments and returns the visit before
// this one: nil on the first ever. One atomic upsert, keyed by the verified
// platform user id; it never reads a user id from the request.
func (s *Service) Visit(ctx context.Context, tenant, person string) (*time.Time, error) {
	if !s.EnabledFor(tenant) || person == "" {
		return nil, ErrNotFound
	}
	var previous *time.Time
	err := s.db.GetContext(ctx, &previous, `INSERT INTO hosting_user_visits AS v (tenant_id,platform_user_id,seen_at)
 VALUES ($1,$2,statement_timestamp())
 ON CONFLICT (tenant_id,platform_user_id) DO UPDATE SET
  previous_seen_at=CASE WHEN v.seen_at<statement_timestamp()-make_interval(secs=>$3) THEN v.seen_at ELSE v.previous_seen_at END,
  seen_at=GREATEST(v.seen_at,statement_timestamp())
 RETURNING previous_seen_at`, tenant, person, visitGap.Seconds())
	return previous, err
}

// lastVisit reads the visit before the current one without moving it, so a
// refetch of the overview never empties "Changed" while someone watches.
func (s *Service) lastVisit(ctx context.Context, tenant, person string) (*time.Time, error) {
	var rows []struct {
		Previous *time.Time `db:"previous_seen_at"`
	}
	err := s.db.SelectContext(ctx, &rows, `SELECT previous_seen_at FROM hosting_user_visits
 WHERE tenant_id=$1 AND platform_user_id=$2`, tenant, person)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0].Previous, nil
}
