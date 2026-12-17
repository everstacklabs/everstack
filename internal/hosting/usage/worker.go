package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

const electionSQL = `SELECT pg_try_advisory_xact_lock(hashtextextended('hosting-usage/'||$1,0)),transaction_timestamp()`

// Run starts immediately, then observes every minute. A stop signal from
// the meter can advance a page sooner. There are no per-guest goroutines.
func (l *Ledger) Run(ctx context.Context, report func(error)) {
	if l == nil || l.db == nil || len(l.queues) == 0 {
		return
	}
	tenants := l.instances.IDs()
	run := func(ctx context.Context, pendingOnly bool) {
		for _, tenant := range tenants {
			if ctx.Err() != nil {
				return
			}
			q := l.queues[tenant]
			if q == nil || (pendingOnly && !q.pending()) {
				continue
			}
			// Give other instances a turn even under sustained load.
			for range 6 {
				won, more, err := l.sweep(ctx, tenant, time.Time{})
				if err != nil && report != nil && ctx.Err() == nil {
					report(errors.New("holding incomplete Hosting usage for retry"))
				}
				if !won || err != nil || !more || ctx.Err() != nil {
					break
				}
			}
		}
	}
	ticker := time.NewTicker(cadence)
	defer ticker.Stop()
	run(ctx, false)
	for {
		select {
		case <-ctx.Done():
			drain, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			run(drain, true)
			cancel()
			return
		case <-ticker.C:
			run(ctx, false)
		case <-l.wake:
			run(ctx, true)
		}
	}
}

// Sweep processes bounded independent pages for one exact instance. It
// returns false without touching storage for an off or unlisted instance.
func (l *Ledger) Sweep(ctx context.Context, tenant string) (bool, error) {
	won, _, err := l.sweep(ctx, tenant, time.Time{})
	return won, err
}

func (l *Ledger) sweep(ctx context.Context, tenant string, cutoff time.Time) (won, more bool, err error) {
	if !l.enabled(tenant) {
		return false, false, nil
	}
	q := l.queues[tenant]
	if !q.running.CompareAndSwap(false, true) {
		return false, false, nil
	}
	defer q.running.Store(false)
	defer func() {
		if err != nil && !errors.Is(err, context.Canceled) {
			l.failures.Add(1)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// Take the in-memory page before the database snapshot. Otherwise a
	// newly committed placement could still be invisible when its proof
	// arrives, and acknowledging that proof would lose a short allocation.
	proofs, lost := q.page()
	tx, err := l.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return false, false, err
	}
	defer tx.Rollback()
	var at time.Time
	if err = tx.QueryRowContext(ctx, electionSQL, tenant).Scan(&won, &at); err != nil || !won {
		return false, false, err
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='250ms'"); err != nil {
		return true, false, err
	}
	if !cutoff.IsZero() {
		at = cutoff
	}
	at = at.UTC().Truncate(time.Microsecond)
	month := monthStart(at)
	retained := month.AddDate(0, -12, 0)
	period, err := l.openMonth(ctx, tx, tenant, at, retained)
	if err != nil {
		return true, false, err
	}
	if period.Closing != "" {
		// Finish the prior UTC month in bounded transactions. In particular
		// do not acknowledge the new month's queue until it can be posted.
		return true, true, tx.Commit()
	}
	if period.Interrupted {
		l.interrupted.Add(1)
	}
	for _, proof := range proofs {
		if proof.End.Before(retained) {
			l.expired.Add(1)
		}
	}
	cursor := ""
	if !period.Scanned {
		cursor, err = scanMembers(ctx, tx, tenant, period.Cursor, at, period.Resume.Time)
		if err != nil {
			return true, false, err
		}
	}
	if err = saveProofs(ctx, tx, tenant, at, proofs); err != nil {
		return true, false, err
	}
	var p postings
	allocations, err := l.processAllocations(ctx, tx, tenant, at, retained, &p)
	if err != nil {
		return true, false, err
	}
	builds, err := l.processBuilds(ctx, tx, tenant, at, retained, &p)
	if err != nil {
		return true, false, err
	}
	if err = p.write(ctx, tx, tenant, month, retained); err != nil {
		return true, false, err
	}
	more = cursor != "" || allocations || builds || len(proofs) == pageSize
	period.Gaps = slices.DeleteFunc(period.Gaps, func(s string) bool { return s == "catching_up" })
	if more {
		period.gap("catching_up")
	}
	if lost > 0 {
		period.gap("allocation_proof_lost")
	}
	// While draining overdue proofs, avoid making the same first page of
	// open machines due again on every pass.
	if _, err = tx.ExecContext(ctx, `UPDATE hosting_usage_periods SET through=$3,machine_cursor=$4,
		resumed_at=$5,revision=revision+1,gaps=$6,members_scanned=$7
		WHERE tenant_id=$1 AND month=$2 AND closed_at IS NULL`, tenant, month.Format(time.DateOnly), at, cursor,
		period.Resume, pq.Array([]string(period.Gaps)), cursor == "" && more); err != nil {
		return true, false, err
	}
	if err = l.pinClosed(ctx, tx, tenant, month, retained); err != nil {
		return true, false, err
	}
	if err = expire(ctx, tx, tenant, at, retained); err != nil {
		return true, false, err
	}
	if err = tx.Commit(); err != nil {
		return true, false, err
	}
	q.ack(len(proofs), lost)
	return true, more, nil
}

type period struct {
	Month       time.Time
	Through     time.Time
	Cursor      string
	Closing     string
	Scanned     bool
	Resume      sql.NullTime
	Gaps        pq.StringArray
	Interrupted bool
}

func (p *period) gap(code string) {
	if !slices.Contains(p.Gaps, code) {
		p.Gaps = append(p.Gaps, code)
	}
}

// Freeze periods in order, before accepting any late evidence. A restart
// with no recent observations ends the old bindings at their last proof.
func (l *Ledger) openMonth(ctx context.Context, tx *sqlx.Tx, tenant string, at, retained time.Time) (period, error) {
	month := monthStart(at)
	var old period
	err := tx.GetContext(ctx, &old, `SELECT month,through,machine_cursor AS cursor,members_scanned AS scanned,resumed_at AS resume,gaps,
		COALESCE(closing_cursor::text,'') AS closing
		FROM hosting_usage_periods WHERE tenant_id=$1 AND closed_at IS NULL`, tenant)
	first := errors.Is(err, sql.ErrNoRows)
	if err != nil && !first {
		return period{}, err
	}
	if !first && at.Before(old.Through) {
		return period{}, errors.New("hosting usage cutoff precedes previous observation")
	}
	interrupted := !first && at.Sub(old.Through) > maxSilence
	if !first && old.Month.Before(month) {
		until := monthStart(old.Month).AddDate(0, 1, 0)
		if interrupted || old.Cursor != "" || slices.Contains(old.Gaps, "catching_up") {
			old.gap("collection_interrupted")
		} else {
			missing, next, err := l.finishCutoff(ctx, tx, tenant, old, until, retained)
			if err != nil {
				return period{}, err
			}
			if missing {
				old.gap("collection_interrupted")
			}
			if next != "" {
				old.Closing = next
				_, err = tx.ExecContext(ctx, `UPDATE hosting_usage_periods SET closing_cursor=$3,gaps=$4
					WHERE tenant_id=$1 AND month=$2 AND closed_at IS NULL`,
					tenant, old.Month.Format(time.DateOnly), next, pq.Array([]string(old.Gaps)))
				return old, err
			}
			old.Through = until
		}
		_, err = tx.ExecContext(ctx, `UPDATE hosting_usage_periods SET closed_at=$3,through=$4,gaps=$5,closing_cursor=NULL
			WHERE tenant_id=$1 AND month=$2 AND closed_at IS NULL`, tenant, old.Month.Format(time.DateOnly), at,
			old.Through, pq.Array([]string(old.Gaps)))
		if err != nil {
			return period{}, err
		}
	}
	if first || old.Month.Before(month) {
		start := at
		if !first && !interrupted {
			start = month
		}
		// The first sweep's cutoff is independent of private machines.
		// Earlier hook evidence is considered only after authorization.
		old = period{Month: month, Through: start, Gaps: pq.StringArray{}}
		if _, err = tx.ExecContext(ctx, `INSERT INTO hosting_usage_periods(tenant_id,month,started_at,through)
			VALUES($1,$2,$3,$3)`, tenant, month.Format(time.DateOnly), start); err != nil {
			return period{}, err
		}
	}
	if interrupted {
		old.gap("collection_interrupted")
		old.Interrupted = true
		old.Resume = sql.NullTime{Time: at, Valid: true}
		old.Cursor = ""
		old.Scanned = false
	}
	return old, nil
}

// A normal minute straddling midnight can finish open windows through the
// boundary. Only already-observed sources still proven across midnight are
// eligible. Never apply a newly arrived settlement retroactively here.
func (l *Ledger) finishCutoff(ctx context.Context, tx *sqlx.Tx, tenant string, old period, until, retained time.Time) (bool, string, error) {
	after := old.Closing
	if after == "" {
		after = uuid.Nil.String()
	}
	var active []allocation
	err := tx.SelectContext(ctx, &active, `SELECT a.allocation_id::text AS id,a.meter_tenant_id AS meter,a.sandbox_id AS machine,
 a.incarnation AS inc,a.machine_class AS class,COALESCE(a.cpu_millis,0) AS cpu,COALESCE(a.memory_mib,0) AS memory,
 a.period_start AS start,a.verified_through AS through,COALESCE(a.hourly_usd::text,'') AS hourly
 FROM hosting_usage_allocations a
 WHERE a.tenant_id=$1 AND a.basis='sandbox' AND a.observed_at<$2 AND a.settled_at IS NULL
 AND (a.period_end IS NULL OR a.period_end>=$2)
 AND a.allocation_id>$3::uuid AND a.verified_through>=$5
 ORDER BY a.allocation_id LIMIT $4`, tenant, until, after, pageSize+1, old.Through.Add(-maxSilence))
	if err != nil {
		return false, "", err
	}
	pending := len(active) > pageSize
	missing := false
	active = active[:min(len(active), pageSize)]
	var ids []string
	for _, a := range active {
		ids = append(ids, a.Machine)
	}
	bindings, err := allocationBindings(ctx, tx, tenant, ids, retained)
	if err != nil {
		return false, "", err
	}
	var live []struct {
		member
		Start sql.NullTime
	}
	if len(ids) > 0 {
		err = tx.SelectContext(ctx, &live, liveMembers+`SELECT m.*,s.billing_started_at AS start FROM members m
			JOIN sandbox_instances s ON s.id=m.sandbox_id AND s.workspace_incarnation=m.incarnation
			 AND s.tenant_id=m.meter_tenant_id AND COALESCE(NULLIF(s.instance_id,''),s.tenant_id)=$1
			WHERE m.sandbox_id=ANY($2::text[]) AND (s.billing_ended_at IS NULL OR s.billing_ended_at>=$3)`, tenant, pq.Array(ids), until)
		if err != nil {
			return false, "", err
		}
	}
	confirmed := map[member]time.Time{}
	for _, m := range live {
		confirmed[m.member] = m.Start.Time
	}
	var p postings
	for _, a := range active {
		ok := false
		for i, b := range bindings[a.Machine] {
			if b.Open && confirmed[b.member].Equal(a.Start) && old.Through.Sub(b.Through) <= maxSilence {
				bindings[a.Machine][i].Through = until
				ok = true
			}
		}
		if !ok {
			missing = true
			continue
		}
		a.Through = until
		a.measure(&p, bindings[a.Machine], until, retained)
	}
	// Include guest outcomes actually observed by midnight. A delayed
	// callback with an earlier monotonic end must remain a correction.
	more, err := l.processBuilds(ctx, tx, tenant, until, retained, &p)
	if err != nil {
		return false, "", err
	}
	next := ""
	if pending || more {
		next = after
		if len(active) > 0 {
			next = active[len(active)-1].ID
		}
	}
	return missing, next, p.write(ctx, tx, tenant, old.Month, retained)
}

// A late proof can be the first evidence of a retained month. Give that
// month an explicit empty, closed cutoff and pin its own book. A stale or
// unavailable pricing cache must not freeze an older version by accident.
func (l *Ledger) pinClosed(ctx context.Context, tx *sqlx.Tx, tenant string, month, retained time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO hosting_usage_periods(tenant_id,month,started_at,through,closed_at,gaps)
		SELECT DISTINCT $1,usage_month,usage_month::timestamp AT TIME ZONE 'UTC',
			usage_month::timestamp AT TIME ZONE 'UTC',now(),ARRAY['unobserved']
		FROM hosting_usage_entries WHERE tenant_id=$1 AND posted_month=$2 AND usage_month<posted_month AND usage_month>=$3
		ON CONFLICT (tenant_id,month) DO NOTHING`, tenant, month.Format(time.DateOnly), retained.Format(time.DateOnly))
	if err != nil || l.prices == nil {
		return err
	}
	var months []time.Time
	if err = tx.SelectContext(ctx, &months, `SELECT month FROM hosting_usage_periods WHERE tenant_id=$1
		AND month>=$2 AND closed_at IS NOT NULL AND price_version IS NULL ORDER BY month LIMIT 13`, tenant, retained.Format(time.DateOnly)); err != nil {
		return err
	}
	if len(months) == 0 {
		return nil
	}
	return optionalInput(ctx, tx, &l.pricesUnavailable, func() error {
		for _, m := range months {
			book := l.prices.ForMonth(m)
			if book == nil {
				l.pricesUnavailable.Add(1)
				continue
			}
			pin := book.Pin()
			result, err := tx.ExecContext(ctx, `UPDATE hosting_usage_periods SET price_version=$3,price_sha256=$4
			WHERE tenant_id=$1 AND month=$2 AND closed_at IS NOT NULL AND price_version IS NULL
			AND ($3,$4)=(SELECT version,encode(sha256,'hex') FROM hosting_price_revisions
				WHERE effective_month<=$2 ORDER BY version DESC LIMIT 1)`, tenant, m.Format(time.DateOnly), pin.Version, pin.SHA256)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n == 0 {
				l.pricesUnavailable.Add(1)
			}
		}
		return nil
	})
}

// Only independently unavailable inputs are optional. Keep constraint
// failures, serialization failures and collector bugs atomic with progress.
func optionalInput(ctx context.Context, tx *sqlx.Tx, failures *atomic.Uint64, read func() error) error {
	if _, err := tx.ExecContext(ctx, "SAVEPOINT hosting_optional_input"); err != nil {
		return err
	}
	if err := read(); err != nil {
		var pg interface{ SQLState() string }
		if !errors.As(err, &pg) {
			return err
		}
		switch pg.SQLState() {
		case "42P01", "42703", "42501", "55P03": // missing table/column, permission, lock timeout
			failures.Add(1)
		default:
			return err
		}
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT hosting_optional_input"); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT hosting_optional_input")
	return err
}

// expiry removes one page of rows older than retention from one table.
// Only fixed internal table names and predicates appear in expiries.
type expiry struct {
	table, condition string
	cutoff           func(at, retained time.Time) any
}

// Each condition must be able to use an index on tenant_id and its column.
// An open allocation (no period_end) is read through the IS NULL branch.
var expiries = []expiry{
	{"readings", "processed_at<$2", func(at, _ time.Time) any { return at.Add(-48 * time.Hour) }},
	{"entries", "posted_month<$2", func(_, retained time.Time) any { return retained.Format(time.DateOnly) }},
	{"builds", "started_at<$2 AND (ended_at IS NULL OR ended_at<$2)", func(_, retained time.Time) any { return retained }},
	{"bindings", "valid_until<$2", func(_, retained time.Time) any { return retained }},
	{"allocations", "(period_end<$2 OR (period_end IS NULL AND verified_through<$2))", func(_, retained time.Time) any { return retained }},
	{"periods", "month<$2", func(_, retained time.Time) any { return retained.Format(time.DateOnly) }},
}

func (e expiry) page() string {
	return fmt.Sprintf(`SELECT ctid FROM hosting_usage_%[1]s WHERE tenant_id=$1 AND %[2]s LIMIT $3 FOR UPDATE SKIP LOCKED`, e.table, e.condition)
}

func expire(ctx context.Context, tx *sqlx.Tx, tenant string, at, retained time.Time) error {
	for _, item := range expiries {
		q := fmt.Sprintf(`DELETE FROM hosting_usage_%s WHERE tenant_id=$1 AND ctid IN (%s)`, item.table, item.page())
		if _, err := tx.ExecContext(ctx, q, tenant, item.cutoff(at, retained), pageSize); err != nil {
			return err
		}
	}
	return nil
}
