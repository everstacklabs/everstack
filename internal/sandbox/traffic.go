package sandbox

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// Traffic directions stored in sandbox_traffic.direction.
const (
	TrafficInbound  = "in"
	TrafficOutbound = "out"
)

const (
	trafficFlushInterval = 5 * time.Second
	// trafficMaxPending bounds the counts held between flushes. Inbound keys
	// are (sandbox, port, status class), so this is only reached by a burst
	// across thousands of sandboxes; new keys are dropped until the next flush.
	// 5,000 rows × 8 columns stays under Postgres's 65,535 bind parameters.
	trafficMaxPending = 5_000
)

type minuteKey struct {
	trafficKey
	minute int64
}

type trafficKey struct {
	tenantID, sandboxID, direction, target, outcome string
}

type trafficCount struct {
	count       int64
	first, last time.Time
}

// TrafficRecorder counts a sandbox's traffic in memory and adds the counts to
// sandbox_traffic every few seconds, so a busy preview costs one upsert per
// (port, status class) per flush rather than one write per request.
type TrafficRecorder struct {
	db *sqlx.DB

	mu      sync.Mutex
	pending map[minuteKey]*trafficCount

	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
}

// NewTrafficRecorder starts a recorder that flushes to db. Call Stop to
// flush what is left and end the loop.
func NewTrafficRecorder(db *sqlx.DB) *TrafficRecorder {
	r := &TrafficRecorder{
		db:      db,
		pending: make(map[minuteKey]*trafficCount),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	go r.run()
	return r
}

// RecordIngress counts one request proxied to an exposed port. status is the
// response status the client got; 0 (an upgraded connection, or a handler
// that never wrote) counts as success.
func (r *TrafficRecorder) RecordIngress(tenantID, sandboxID string, port, status int) {
	if r == nil || sandboxID == "" {
		return
	}
	r.add(trafficKey{tenantID, sandboxID, TrafficInbound, strconv.Itoa(port), statusClass(status)}, time.Now())
}

// TrafficTargetSSH is the inbound target for SSH connections, stored beside
// the port numbers that HTTP requests are counted under.
const TrafficTargetSSH = "ssh"

// RecordSSH counts one authenticated SSH connection to a sandbox.
func (r *TrafficRecorder) RecordSSH(tenantID, sandboxID string) {
	if r == nil || sandboxID == "" {
		return
	}
	r.add(trafficKey{tenantID, sandboxID, TrafficInbound, TrafficTargetSSH, statusClass(0)}, time.Now())
}

func statusClass(status int) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	default:
		return "2xx"
	}
}

func (r *TrafficRecorder) add(k trafficKey, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := minuteKey{k, now.Unix() / 60}
	if c, ok := r.pending[key]; ok {
		c.count++
		if now.After(c.last) {
			c.last = now
		}
		if now.Before(c.first) {
			c.first = now
		}
		return
	}
	if len(r.pending) >= trafficMaxPending {
		return
	}
	r.pending[key] = &trafficCount{count: 1, first: now, last: now}
}

func (r *TrafficRecorder) run() {
	defer close(r.done)
	t := time.NewTicker(trafficFlushInterval)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			r.flush()
		case <-r.stop:
			r.flush()
			return
		}
	}
}

// Stop flushes the remaining counts and ends the flush loop.
func (r *TrafficRecorder) Stop() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() { close(r.stop) })
	<-r.done
}

func (r *TrafficRecorder) flush() {
	r.mu.Lock()
	batch := r.pending
	r.pending = make(map[minuteKey]*trafficCount, len(batch))
	r.mu.Unlock()
	if len(batch) == 0 || r.db == nil {
		return
	}

	// A fixed key order keeps concurrent flushes from two gateways locking
	// the same rows in opposite orders.
	keys := make([]minuteKey, 0, len(batch))
	for k := range batch {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.tenantID != b.tenantID {
			return a.tenantID < b.tenantID
		}
		if a.sandboxID != b.sandboxID {
			return a.sandboxID < b.sandboxID
		}
		if a.direction != b.direction {
			return a.direction < b.direction
		}
		if a.target != b.target {
			return a.target < b.target
		}
		if a.outcome != b.outcome {
			return a.outcome < b.outcome
		}
		return a.minute < b.minute
	})

	const cols = 8
	args := make([]interface{}, 0, len(batch)*cols)
	rows := make([]string, 0, len(batch))
	for _, k := range keys {
		c := batch[k]
		n := len(args)
		ph := make([]string, cols)
		for i := range ph {
			ph[i] = "$" + strconv.Itoa(n+i+1)
		}
		rows = append(rows, "("+strings.Join(ph, ",")+")")
		args = append(args, k.tenantID, k.sandboxID, k.direction, k.target, k.outcome, c.count, c.first, c.last)
	}
	q := `WITH input AS (
        SELECT tenant_id::text, sandbox_id::text, direction::text, target::text, outcome::text,
               count::bigint, first_seen::timestamptz, last_seen::timestamptz
        FROM (VALUES ` + strings.Join(rows, ",") + `) AS v(tenant_id,sandbox_id,direction,target,outcome,count,first_seen,last_seen)
    ), history AS (
        INSERT INTO sandbox_network_activity (tenant_id,sandbox_id,minute,direction,target,outcome,source,count,first_seen,last_seen)
        SELECT tenant_id,sandbox_id,date_trunc('minute',first_seen),direction,target,outcome,'gateway',count,first_seen,last_seen
        FROM input ORDER BY tenant_id,sandbox_id,direction,target,outcome,first_seen
        ON CONFLICT (tenant_id,sandbox_id,minute,direction,target,outcome,source) DO UPDATE SET
            count=sandbox_network_activity.count+EXCLUDED.count,
            first_seen=LEAST(sandbox_network_activity.first_seen,EXCLUDED.first_seen),
            last_seen=GREATEST(sandbox_network_activity.last_seen,EXCLUDED.last_seen)
    )
    INSERT INTO sandbox_traffic (tenant_id,sandbox_id,direction,target,outcome,count,first_seen,last_seen)
    SELECT tenant_id,sandbox_id,direction,target,outcome,SUM(count),MIN(first_seen),MAX(last_seen)
    FROM input GROUP BY tenant_id,sandbox_id,direction,target,outcome ORDER BY tenant_id,sandbox_id,direction,target,outcome
		ON CONFLICT (tenant_id, sandbox_id, direction, target, outcome) DO UPDATE SET
			count = sandbox_traffic.count + EXCLUDED.count,
			first_seen = LEAST(sandbox_traffic.first_seen, EXCLUDED.first_seen),
			last_seen = GREATEST(sandbox_traffic.last_seen, EXCLUDED.last_seen)`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := r.db.ExecContext(ctx, q, args...); err != nil {
		logger.WithError(err).WithField("rows", len(batch)).Warn("sandbox traffic: flush failed; counts dropped")
	}
}

// TrafficRow is one aggregated row of a sandbox's traffic.
type TrafficRow struct {
	Direction string    `db:"direction" json:"direction"`
	Target    string    `db:"target" json:"target"`
	Outcome   string    `db:"outcome" json:"outcome"`
	Count     int64     `db:"count" json:"count"`
	FirstSeen time.Time `db:"first_seen" json:"first_seen"`
	LastSeen  time.Time `db:"last_seen" json:"last_seen"`
}

// ListSandboxTraffic returns a sandbox's traffic rows, most recent first.
// Callers must have checked that tenantID owns sandboxID.
func ListSandboxTraffic(ctx context.Context, db *sqlx.DB, tenantID, sandboxID string) ([]TrafficRow, error) {
	rows := []TrafficRow{}
	if db == nil {
		return rows, nil
	}
	err := db.SelectContext(ctx, &rows, `SELECT direction, target, outcome, count, first_seen, last_seen
		FROM sandbox_traffic WHERE tenant_id = $1 AND sandbox_id = $2
		ORDER BY last_seen DESC LIMIT 500`, tenantID, sandboxID)
	return rows, err
}
