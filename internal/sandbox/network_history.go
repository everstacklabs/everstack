package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/retention"
)

type dnsHistoryKey struct{}

func WithDNSHistory(ctx context.Context) context.Context {
	return context.WithValue(ctx, dnsHistoryKey{}, true)
}
func DNSHistoryRequested(ctx context.Context) bool { return ctx.Value(dnsHistoryKey{}) == true }

type NetworkBucket struct {
	Start   time.Time `db:"start" json:"start"`
	RX      *int64    `db:"rx" json:"rx"`
	TX      *int64    `db:"tx" json:"tx"`
	Seconds float64   `db:"seconds" json:"seconds"`
}

// NetworkHistory returns observed byte deltas. A gap, counter reset or new run needs
// a fresh baseline. A left join preserves the distinction between silence and missing data.
func NetworkHistory(ctx context.Context, db *sqlx.DB, tenant, id string, start, end time.Time, width int) ([]NetworkBucket, error) {
	if db == nil {
		return nil, errors.New("network history storage unavailable")
	}
	var rows []NetworkBucket
	err := db.SelectContext(ctx, &rows, `
        WITH series AS (
            SELECT generate_series($3::timestamptz,$4::timestamptz - interval '1 second',$5::int * interval '1 second') AS start
        ), readings AS (
            SELECT collected_at,rx-lag(rx) OVER w AS rx,tx-lag(tx) OVER w AS tx,
                   extract(epoch from collected_at-lag(collected_at) OVER w) AS seconds
            FROM sandbox_network_samples WHERE tenant_id=$1 AND sandbox_id=$2
            AND collected_at >= $3::timestamptz - interval '75 seconds' AND collected_at < $4
            WINDOW w AS (PARTITION BY run_start ORDER BY collected_at)
        ), totals AS (
            SELECT date_bin($5::int * interval '1 second',collected_at,$3::timestamptz) AS start,
                   sum(rx)::bigint AS rx,sum(tx)::bigint AS tx,sum(seconds) AS seconds
            FROM readings WHERE collected_at >= $3 AND seconds BETWEEN 1 AND 75 AND rx>=0 AND tx>=0 GROUP BY 1
        )
        SELECT series.start,rx,tx,coalesce(seconds,0) AS seconds FROM series LEFT JOIN totals USING(start) ORDER BY start`, tenant, id, start, end, width)
	return rows, err
}

// NetworkActivity groups the observed decisions or requests within a minute-aligned interval.
func NetworkActivity(ctx context.Context, db *sqlx.DB, tenant, id string, start, end time.Time) ([]TrafficRow, error) {
	rows := []TrafficRow{}
	err := db.SelectContext(ctx, &rows, `WITH totals AS (
            SELECT direction,target,outcome,SUM(count)::bigint AS count,MIN(first_seen) AS first_seen,MAX(last_seen) AS last_seen
            FROM sandbox_network_activity WHERE tenant_id=$1 AND sandbox_id=$2 AND minute >= $3 AND minute < $4
            GROUP BY direction,target,outcome
        ), targets AS (
            SELECT direction,target,row_number() OVER (PARTITION BY direction ORDER BY sum(count) DESC,target) AS rank
            FROM totals GROUP BY direction,target
        )
        SELECT direction,target,outcome,count,first_seen,last_seen FROM totals JOIN targets USING(direction,target)
        WHERE rank<=101 ORDER BY rank,direction,target,outcome`, tenant, id, start, end)
	return rows, err
}

// CollectStats samples one allocation without renewing its idle timer. The collector and
// the last sample before teardown share this path so short-lived DNS activity is retained.
func (m *SandboxManager) CollectStats(ctx context.Context, inst *Instance) (*ContainerStats, error) {
	if m.db == nil {
		return m.backend.Stats(ctx, inst.ID)
	}
	tenantCtx := contextkeys.WithTenantID(ctx, inst.Config.TenantID)
	allowDNS := !retention.Enabled(tenantCtx)
	if allowDNS {
		tenantCtx = WithDNSHistory(tenantCtx)
	}
	stats, err := m.backend.Stats(tenantCtx, inst.ID)
	if err == nil && stats != nil {
		if writeErr := saveNetwork(ctx, m.db, inst, stats, allowDNS); writeErr != nil {
			logger.WithError(writeErr).WithField("sandbox_id", inst.ID).Warn("could not save sandbox network history")
		}
	}
	return stats, err
}

func saveNetwork(ctx context.Context, db *sqlx.DB, inst *Instance, stats *ContainerStats, allowDNS bool) error {
	if stats.NetworkCountersAvailable {
		run := inst.BillingStartedAt
		if run.IsZero() {
			run = inst.CreatedAt
		}
		_, err := db.ExecContext(ctx, `INSERT INTO sandbox_network_samples(tenant_id,sandbox_id,collected_at,run_start,rx,tx)
            VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`, inst.Config.TenantID, inst.ID, stats.Timestamp, run, stats.NetworkRxBytes, stats.NetworkTxBytes)
		if err != nil {
			return err
		}
	}
	if !allowDNS || stats.DNSSource == "" || len(stats.DNSCounts) == 0 {
		return nil
	}
	payload, err := json.Marshal(stats.DNSCounts)
	if err != nil {
		return err
	}
	// Each DNS proxy supplies its own source ID. Repeated polls and overlapping
	// gateway collectors can safely replay totals for the same source/minute.
	_, err = db.ExecContext(ctx, `INSERT INTO sandbox_network_activity(tenant_id,sandbox_id,minute,direction,target,outcome,source,count,first_seen,last_seen)
        SELECT $1,$2,date_trunc('minute',to_timestamp(d."FirstUnix")),'out',d."Domain",d."Action",$3,d."Count",to_timestamp(d."FirstUnix"),to_timestamp(d."LastUnix")
        FROM jsonb_to_recordset($4::jsonb) AS d("Domain" text,"Action" text,"Count" bigint,"FirstUnix" bigint,"LastUnix" bigint)
        WHERE d."Action" IN ('allowed','blocked') AND to_timestamp(d."LastUnix") >= now()-interval '24 hours'
        ORDER BY d."FirstUnix",d."Domain",d."Action"
        ON CONFLICT (tenant_id,sandbox_id,minute,direction,target,outcome,source) DO UPDATE SET
        count=EXCLUDED.count, last_seen=EXCLUDED.last_seen,first_seen=LEAST(sandbox_network_activity.first_seen,EXCLUDED.first_seen)
        WHERE sandbox_network_activity.count < EXCLUDED.count`, inst.Config.TenantID, inst.ID, stats.DNSSource, string(payload))
	return err
}
