package sandbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// UsageRange is half-open. Each started second belongs to the interval
// containing its beginning. Consecutive reports therefore cover each paid
// second exactly once, even when the allocation began between seconds.
type UsageRange struct {
	Start, End    time.Time
	Order         string
	Limit, Offset int
}

type UsageReport struct {
	Rows                                           []UsageRow
	Total, EstimatedCount, DeletedCount            int
	ComputeSeconds, Runs                           int64
	SettledUSD, EstimatedUSD, TotalUSD, DeletedUSD float64
	Revision                                       string
}

type UsageRow struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ShortCode   string  `json:"short_code"`
	Deleted     bool    `json:"deleted"`
	Seconds     int64   `json:"seconds"`
	Runs        int64   `json:"runs"`
	Settled     float64 `json:"settled"`
	Estimated   float64 `json:"estimated"`
	Total       float64 `json:"total"`
	HasEstimate bool    `json:"has_estimate"`
}

var usageOrders = map[string]string{
	"": "total DESC", "cost_desc": "total DESC", "cost_asc": "total ASC",
	"seconds_desc": "seconds DESC", "seconds_asc": "seconds ASC",
	"name_desc": "lower(COALESCE(NULLIF(name, ''), id)) DESC",
	"name_asc":  "lower(COALESCE(NULLIF(name, ''), id)) ASC",
}

func (r UsageRange) Valid() bool {
	_, ok := usageOrders[r.Order]
	return ok && !r.Start.IsZero() && r.Start.Before(r.End) && r.Offset >= 0 && r.Limit > 0 && r.Limit <= 250
}

type pendingUsage struct {
	ID      string  `json:"id"`
	Seconds int64   `json:"seconds"`
	Cost    float64 `json:"cost"`
}

// ComputeUsage uses the same repeatable-read snapshot for both sides of
// settlement. Only open allocations need current pricing. PostgreSQL does
// the per-sandbox aggregation, ordering and paging, including purged IDs.
func (m *SandboxManager) ComputeUsage(ctx context.Context, db *sqlx.DB, tenantID string, r UsageRange) (*UsageReport, error) {
	if m == nil || db == nil || tenantID == "" || !r.Valid() {
		return nil, errors.New("invalid usage scope or period")
	}
	return m.computeUsage(ctx, db, tenantID, r, nil)
}

func (m *SandboxManager) computeUsage(ctx context.Context, db *sqlx.DB, tenantID string, r UsageRange, fallback *computeTerms) (*UsageReport, error) {
	tx, err := db.BeginTxx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Fetch only the billing dimensions, never shell environment or keys.
	var windows []struct {
		ID     string    `db:"id"`
		Config []byte    `db:"resources"`
		Terms  []byte    `db:"billing_terms"`
		Start  time.Time `db:"started"`
		End    time.Time `db:"ended"`
	}
	err = tx.SelectContext(ctx, &windows, `
		SELECT s.id,s.billing_terms, jsonb_build_object('cpu_limit',s.config->'cpu_limit','memory_mb',s.config->'memory_mb',
			'disk_mb',s.config->'disk_mb','metered',s.config->'metered') resources,
			s.billing_started_at started, LEAST(s.billing_ended_at,$3::timestamptz) ended
		FROM sandbox_instances s
		WHERE s.tenant_id=$1 AND s.billing_started_at < $3 AND s.destroyed_at IS NULL
		  AND (s.billing_ended_at IS NULL OR s.billing_ended_at > $2)
		  AND NOT EXISTS (SELECT 1 FROM sandbox_usage_records u
		    WHERE u.tenant_id=s.tenant_id AND u.sandbox_id=s.id AND u.period_start=s.billing_started_at)`, tenantID, r.Start, r.End)
	if err != nil {
		return nil, fmt.Errorf("read pending allocations: %w", err)
	}
	pending := make([]pendingUsage, 0, len(windows))
	for _, w := range windows {
		cfg, err := parseInstanceConfig(w.Config)
		if err != nil {
			return nil, errors.New("unable to price sandbox resources")
		}
		var terms computeTerms
		if len(w.Terms) > 0 {
			terms, err = decodeComputeTerms(w.Terms)
		} else if fallback != nil {
			terms = *fallback
		} else {
			// An upgrade window needs the operator settings and possibly
			// a separate tenant lookup. Release this connection first, then
			// reread both sides on a fresh snapshot, even with a pool of one.
			if err := tx.Rollback(); err != nil {
				return nil, err
			}
			terms, err = m.currentComputeTerms(ctx, tenantID)
			if err != nil {
				return nil, fmt.Errorf("read pending compute terms: %w", err)
			}
			return m.computeUsage(ctx, db, tenantID, r, &terms)
		}
		if err != nil {
			return nil, fmt.Errorf("read pending compute terms: %w", err)
		}
		costAtEnd, seconds := computeSandboxCost(cfg, w.Start, w.End, terms.Pricing, terms.multiplier())
		cost := costAtEnd.TotalUSD
		if w.Start.Before(r.Start) {
			before, elapsed := computeSandboxCost(cfg, w.Start, r.Start, terms.Pricing, terms.multiplier())
			cost -= before.TotalUSD
			seconds -= elapsed
		}
		if seconds > 0 {
			pending = append(pending, pendingUsage{w.ID, seconds, cost})
		}
	}
	data, err := json.Marshal(pending)
	if err != nil {
		return nil, err
	}

	// Keep the original rate, discounts and any waived charges. Subtract
	// cumulative shares at the two boundaries, using the actual stored total
	// at period_end so adjacent months reconcile even for historical rows.
	q := `
	WITH clipped AS (
		SELECT sandbox_id AS id, duration_seconds, cost_total_usd::numeric AS cost,
			(CASE WHEN period_end<=$3 THEN duration_seconds ELSE
				LEAST(duration_seconds,ceil(EXTRACT(epoch FROM ($3::timestamptz-period_start)))::bigint) END
			- CASE WHEN period_start>=$2 THEN 0 ELSE
				LEAST(duration_seconds,ceil(EXTRACT(epoch FROM ($2::timestamptz-period_start)))::bigint) END) AS seconds
		FROM sandbox_usage_records
		WHERE tenant_id=$1 AND period_end>$2 AND period_start<$3 AND duration_seconds>0
	), parts AS (
		SELECT id,sum(seconds)::bigint AS seconds,count(*) AS runs,
			sum(CASE WHEN seconds=duration_seconds THEN cost ELSE cost*seconds/duration_seconds END) AS settled,
			0::numeric AS estimated,false AS has_estimate FROM clipped WHERE seconds>0 GROUP BY id
		UNION ALL
		SELECT id,seconds,1,0::numeric,cost,true FROM jsonb_to_recordset($4::jsonb) x(id text,seconds bigint,cost numeric)
	), combined AS (
		SELECT id,sum(seconds)::bigint AS seconds,sum(runs)::bigint AS runs,sum(settled) AS settled,
			sum(estimated) AS estimated,sum(settled+estimated) AS total,bool_or(has_estimate) AS has_estimate
		FROM parts GROUP BY id
	), items AS (
		SELECT c.*,COALESCE(s.name,'') AS name,COALESCE(s.short_code,'') AS short_code,
			(s.id IS NULL OR s.destroyed_at IS NOT NULL OR s.lifecycle_state IN ('deleted','terminated')) AS deleted
		FROM combined c LEFT JOIN sandbox_instances s ON s.tenant_id=$1 AND s.id=c.id
	), ranked AS (
		SELECT i.*,row_number() OVER (ORDER BY ` + usageOrders[r.Order] + `,id ASC) AS pos FROM items i
	)
	SELECT count(*),count(*) FILTER (WHERE has_estimate),count(*) FILTER (WHERE deleted),
		COALESCE(sum(seconds),0),COALESCE(sum(runs),0),COALESCE(sum(settled),0),COALESCE(sum(estimated),0),
		COALESCE(sum(total),0),COALESCE(sum(total) FILTER (WHERE deleted),0),
		md5(COALESCE(string_agg(md5(row_to_json(ranked)::text),'' ORDER BY pos),'')),
		COALESCE(json_agg(ranked ORDER BY pos) FILTER (WHERE pos > $5 AND pos <= $6),'[]'::json)
	FROM ranked`
	var report UsageReport
	var page []byte
	err = tx.QueryRowxContext(ctx, q, tenantID, r.Start, r.End, string(data), r.Offset, r.Offset+r.Limit).Scan(
		&report.Total, &report.EstimatedCount, &report.DeletedCount, &report.ComputeSeconds, &report.Runs,
		&report.SettledUSD, &report.EstimatedUSD, &report.TotalUSD, &report.DeletedUSD, &report.Revision, &page)
	if err != nil {
		return nil, fmt.Errorf("aggregate sandbox compute: %w", err)
	}
	if err = json.Unmarshal(page, &report.Rows); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &report, nil
}
