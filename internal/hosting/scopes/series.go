package scopes

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
)

const (
	seriesBucket    = 15 * time.Minute
	seriesWindow    = 2 * time.Hour
	seriesRetention = 8 * 24 * time.Hour
)

const seriesElectionSQL = `SELECT pg_try_advisory_xact_lock(hashtextextended('hosting-scopes-series/'||$1,0))`

// The bucket origin is fixed so every gateway computes the same edges.
const binOrigin = `TIMESTAMPTZ '2000-01-01 00:00:00+00'`

// seriesSource recomputes [$2,$3) for tenant $1 and upserts whole buckets.
// Each statement aggregates per resource before the upsert, so one INSERT
// never touches the same key twice. A resource with no source rows in a
// bucket gets no row: the bucket keeps whatever an earlier pass wrote.
type seriesSource struct {
	name string
	// uuidTenant sources bind the tenant as $4 uuid and are skipped for an
	// instance id that is not a uuid.
	uuidTenant bool
	sql        string
}

var seriesSources = []seriesSource{
	{
		// hosting_request_minutes is per placement and cascades with it.
		// Write it under the placement's resource, so a move keeps history.
		// A recount only grows a bucket: removing and placing a resource
		// again deletes the old placement's minutes, and a recount of the
		// same bucket must not drop what an earlier pass counted. Requests
		// that arrive after that pass on the new placement are then counted
		// only where they exceed the stored value, an undercount, never a
		// loss. Buckets leave only through expiry.
		name: "request_minutes",
		sql: `INSERT INTO hosting_resource_series (tenant_id,kind,resource_id,metric,bucket,value)
 SELECT $1,x.kind,x.resource_id,m.metric,x.bucket,m.value FROM (
  SELECT h.kind,COALESCE(h.sandbox_id,h.service_id)::text AS resource_id,
   date_bin('15 minutes',r.minute,` + binOrigin + `) AS bucket,
   sum(r.requests)::float8 AS requests,sum(r.failed_requests)::float8 AS failed
  FROM hosting_request_minutes r
  JOIN hosting_placements h ON h.tenant_id=r.tenant_id AND h.placement_id=r.placement_id
  WHERE r.tenant_id=$1 AND r.minute>=$2 AND r.minute<$3
  GROUP BY 1,2,3
 ) x CROSS JOIN LATERAL (VALUES ('requests',x.requests),('failed_requests',x.failed)) m(metric,value)
 ON CONFLICT (tenant_id,kind,resource_id,metric,bucket) DO UPDATE SET value=GREATEST(hosting_resource_series.value,EXCLUDED.value)`,
	},
	{
		// function_executions.tenant_id is the instance id as a uuid. A call
		// counts as failed once it completed without success.
		name:       "function_executions",
		uuidTenant: true,
		sql: `INSERT INTO hosting_resource_series (tenant_id,kind,resource_id,metric,bucket,value)
 SELECT $1,'function',x.function_id,m.metric,x.bucket,m.value FROM (
  SELECT e.function_id::text AS function_id,date_bin('15 minutes',e.created_at,` + binOrigin + `) AS bucket,
   count(*)::float8 AS calls,(count(*) FILTER (WHERE e.completed_at IS NOT NULL AND NOT e.success))::float8 AS failed
  FROM function_executions e
  WHERE e.tenant_id=$4::uuid AND e.created_at>=$2 AND e.created_at<$3
  GROUP BY 1,2
 ) x CROSS JOIN LATERAL (VALUES ('calls',x.calls),('failed_calls',x.failed)) m(metric,value)
 ON CONFLICT (tenant_id,kind,resource_id,metric,bucket) DO UPDATE SET value=EXCLUDED.value`,
	},
}

// Rollup recomputes, per source, every 15 minute bucket from the source's
// watermark to now, bounded to the last two hours, then advances the
// watermark. A 30 minute outage is repaired by the next pass; a longer gap
// than two hours stays a gap, never a zero. Re-runs are idempotent.
func (s *Service) Rollup(ctx context.Context, tenant string) error {
	if !s.EnabledFor(tenant) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var errs []error
	for _, src := range seriesSources {
		if src.uuidTenant {
			if id, err := uuid.Parse(tenant); err != nil || id.String() != tenant {
				continue
			}
		}
		if err := s.rollupSource(ctx, tenant, src); err != nil {
			errs = append(errs, err)
		}
	}
	if err := s.sweepSeries(ctx, tenant); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (s *Service) rollupSource(ctx context.Context, tenant string, src seriesSource) error {
	tx, err := s.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var won bool
	if err = tx.QueryRowContext(ctx, seriesElectionSQL, tenant).Scan(&won); err != nil || !won {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO hosting_series_watermarks (tenant_id,source,through)
 VALUES ($1,$2,'-infinity') ON CONFLICT DO NOTHING`, tenant, src.name); err != nil {
		return err
	}
	var through, now time.Time
	err = tx.QueryRowContext(ctx, `SELECT CASE WHEN isfinite(through) THEN through ELSE 'epoch' END,transaction_timestamp()
 FROM hosting_series_watermarks WHERE tenant_id=$1 AND source=$2
 LIMIT 1 FOR UPDATE SKIP LOCKED`, tenant, src.name).Scan(&through, &now)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	from, to, next := rollupRange(through, now)
	if from.Before(to) {
		args := []any{tenant, from, to}
		if src.uuidTenant {
			args = append(args, tenant)
		}
		if _, err = tx.ExecContext(ctx, src.sql, args...); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE hosting_series_watermarks SET through=GREATEST(through,$3)
 WHERE tenant_id=$1 AND source=$2`, tenant, src.name, next); err != nil {
		return err
	}
	return tx.Commit()
}

// rollupRange returns the half-open range to recompute and the next
// watermark. The start is the watermark's bucket, but never earlier than
// the first bucket wholly inside the two hour window: request minutes
// older than two hours are expired, and recomputing a partly expired
// bucket would shrink it. The next watermark is the bucket before the
// current one, so late writes into a just-closed bucket are recounted.
func rollupRange(through, now time.Time) (from, to, next time.Time) {
	floor := ceilBucket(now.Add(-seriesWindow))
	from = floorBucket(through)
	if from.Before(floor) {
		from = floor
	}
	to = now
	next = floorBucket(now).Add(-seriesBucket)
	if next.Before(from) {
		next = from
	}
	return from, to, next
}

func floorBucket(t time.Time) time.Time {
	return t.UTC().Truncate(seriesBucket)
}

func ceilBucket(t time.Time) time.Time {
	f := floorBucket(t)
	if f.Equal(t.UTC()) {
		return f
	}
	return f.Add(seriesBucket)
}

// sweepSeries removes buckets older than eight days, bounded per pass.
func (s *Service) sweepSeries(ctx context.Context, tenant string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM hosting_resource_series WHERE tenant_id=$1 AND ctid IN (
 SELECT ctid FROM hosting_resource_series WHERE tenant_id=$1 AND bucket<now()-make_interval(secs=>$2)
 LIMIT $3 FOR UPDATE SKIP LOCKED)`, tenant, seriesRetention.Seconds(), 5*sweepLimit)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	s.swept.Add(uint64(n))
	return nil
}
