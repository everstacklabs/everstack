package scopes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// Pass reports one reconciler pass for one tenant. Won is false when another
// gateway holds the tenant election; nothing is read or written then.
// Repairs is the total over Causes.
type Pass struct {
	Won              bool
	Repairs, Skipped int
	Causes           map[string]int
}

// Repair causes. Reopen and close_unverified happen in normal operation;
// every other cause means a trigger missed a write (drift), which is what
// the Phase 1 gate of zero repairs is about.
const (
	// The machine is live again for the tenant after an observed close, as
	// when ownership moves away and back (the machine trigger only closes).
	CauseReopen = "reopen"
	// An interval uncertain from its open and never verified live: its
	// trigger opened it on a machine that was not live, or a repair open
	// raced a delete. A missed close of any other interval is drift.
	CauseCloseUnverified = "close_unverified"
	// A live row with no interval, open or closed: a trigger open was lost.
	CauseOpenMissed = "open_missed"
	// An interval verified live earlier whose close was lost.
	CauseCloseMissed = "close_missed"
	// A private marker whose restriction was lost.
	CauseRestrict = "restrict"
	// Another tenant's open target on a machine now live for this tenant.
	CauseClipForeign = "clip_foreign"
)

// Causes lists every cause, normal ones first.
var Causes = []string{CauseReopen, CauseCloseUnverified, CauseOpenMissed, CauseCloseMissed, CauseRestrict, CauseClipForeign}

// NormalCause reports whether a repair of this cause is expected without
// any trigger failure.
func NormalCause(cause string) bool {
	return cause == CauseReopen || cause == CauseCloseUnverified
}

// Drift is the number of repairs that mean a trigger missed a write.
func (p Pass) Drift() int {
	n := 0
	for cause, c := range p.Causes {
		if !NormalCause(cause) {
			n += c
		}
	}
	return n
}

func (p *Pass) add(causes map[string]int) {
	if p.Causes == nil {
		p.Causes = make(map[string]int)
	}
	for cause, n := range causes {
		p.Causes[cause] += n
		p.Repairs += n
	}
}

// The reconciler repairs what a swallowed trigger error or a missed write
// left behind. Per interval:
//   - matches liveness: verified_through advances to now;
//   - has a marker: restricted becomes true, never false;
//   - open but not live: closed at verified_through, uncertain;
//   - a live row with no open interval: opened from now, uncertain, never
//     backdated. A missed open is lost history, as in the usage ledger.
//
// Each machine is repaired in its own short transaction under
// pg_try_advisory_xact_lock(LockClass, hashtext(sandbox_id)). A busy machine
// is skipped until the next pass, so the reconciler never holds two machine
// locks and cannot form a cycle with a deploy that inserts markers.

// repair is one statement of a repair transaction. Only statements with a
// cause count as repairs; advancing verified_through does not.
type repair struct {
	sql   string
	cause string
}

// placementRepairs builds the statements for one page of placement
// intervals. onI selects the page on intervals i, onL on live rows l.
func placementRepairs(onI, onL string) []repair {
	live := `SELECT 1 FROM (` + livePlacements + `) l WHERE l.tenant_id=$1 AND ` + placementIdentity
	return []repair{
		{sql: `UPDATE hosting_placement_intervals i SET verified_through=GREATEST(i.verified_through,now())
 WHERE i.tenant_id=$1 AND ` + onI + ` AND i.valid_until IS NULL AND EXISTS (` + live + `)`},
		{cause: CauseCloseUnverified, sql: `UPDATE hosting_placement_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.tenant_id=$1 AND ` + onI + ` AND i.valid_until IS NULL AND i.uncertain AND i.verified_through=i.valid_from AND NOT EXISTS (` + live + `)`},
		{cause: CauseCloseMissed, sql: `UPDATE hosting_placement_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.tenant_id=$1 AND ` + onI + ` AND i.valid_until IS NULL AND NOT EXISTS (` + live + `)`},
		{cause: CauseReopen, sql: placementOpen(onL, true)},
		{cause: CauseOpenMissed, sql: placementOpen(onL, false)},
		{cause: CauseRestrict, sql: `UPDATE hosting_placement_intervals i SET restricted=true
 WHERE i.tenant_id=$1 AND ` + onI + ` AND i.sandbox_id IS NOT NULL AND NOT i.restricted
 AND EXISTS (SELECT 1 FROM sandbox_app_private_machines m WHERE m.sandbox_id=i.sandbox_id AND m.incarnation=i.incarnation)`},
	}
}

// placementOpen opens an uncertain interval from now for every live row
// with no open interval. seen selects rows that had an interval before.
func placementOpen(onL string, seen bool) string {
	had := `NOT EXISTS`
	if seen {
		had = `EXISTS`
	}
	return `INSERT INTO hosting_placement_intervals (tenant_id,placement_id,project_id,environment_id,
 component_id,kind,resource_id,sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through,uncertain)
 SELECT l.tenant_id,l.placement_id,l.project_id,l.environment_id,l.component_id,l.kind,l.resource_id,
 l.sandbox_id,l.incarnation,l.machine_tenant,
 l.sandbox_id IS NOT NULL AND hosting_interval_restricted(l.sandbox_id,l.incarnation),now(),now(),true
 FROM (` + livePlacements + `) l WHERE l.tenant_id=$1 AND ` + onL + `
 AND NOT EXISTS (SELECT 1 FROM hosting_placement_intervals i WHERE i.tenant_id=$1 AND i.valid_until IS NULL AND ` + placementIdentity + `)
 AND ` + had + ` (SELECT 1 FROM hosting_placement_intervals i WHERE i.tenant_id=$1 AND i.placement_id=l.placement_id
  AND i.valid_until IS NOT NULL)
 ON CONFLICT (tenant_id,placement_id) WHERE valid_until IS NULL DO NOTHING`
}

// targetOpen is placementOpen for the target intervals of machine $2.
func targetOpen(seen bool) string {
	had := `NOT EXISTS`
	if seen {
		had = `EXISTS`
	}
	return `INSERT INTO hosting_app_target_intervals (tenant_id,origin_sandbox_id,origin_incarnation,
 release_id,position,sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through,uncertain)
 SELECT l.tenant_id,l.origin_sandbox_id,l.origin_incarnation,l.release_id,l.position,l.sandbox_id,l.incarnation,
 l.machine_tenant,hosting_interval_restricted(l.sandbox_id,l.incarnation),now(),now(),true
 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND l.sandbox_id=$2
 AND NOT EXISTS (SELECT 1 FROM hosting_app_target_intervals i WHERE i.tenant_id=$1 AND i.valid_until IS NULL AND ` + targetIdentity + `)
 AND ` + had + ` (SELECT 1 FROM hosting_app_target_intervals i WHERE i.tenant_id=$1 AND i.sandbox_id=l.sandbox_id
  AND i.release_id=l.release_id AND i.incarnation=l.incarnation AND i.valid_until IS NOT NULL)
 ON CONFLICT (sandbox_id) WHERE valid_until IS NULL DO NOTHING`
}

// targetRepairs builds the statements for the target intervals of machine $2.
func targetRepairs() []repair {
	live := `SELECT 1 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND ` + targetIdentity
	return []repair{
		{sql: `UPDATE hosting_app_target_intervals i SET verified_through=GREATEST(i.verified_through,now())
 WHERE i.tenant_id=$1 AND i.sandbox_id=$2 AND i.valid_until IS NULL AND EXISTS (` + live + `)`},
		{cause: CauseCloseUnverified, sql: `UPDATE hosting_app_target_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.tenant_id=$1 AND i.sandbox_id=$2 AND i.valid_until IS NULL AND i.uncertain AND i.verified_through=i.valid_from AND NOT EXISTS (` + live + `)`},
		{cause: CauseCloseMissed, sql: `UPDATE hosting_app_target_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.tenant_id=$1 AND i.sandbox_id=$2 AND i.valid_until IS NULL AND NOT EXISTS (` + live + `)`},
		// A stale pool of a former owner: the machine is live for $1 now, so
		// no other tenant can still be serving from it. This only clips, as
		// the target trigger does when it opens over a stale row.
		{cause: CauseClipForeign, sql: `UPDATE hosting_app_target_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.sandbox_id=$2 AND i.tenant_id<>$1 AND i.valid_until IS NULL
 AND EXISTS (SELECT 1 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND l.sandbox_id=$2)`},
		{cause: CauseReopen, sql: targetOpen(true)},
		{cause: CauseOpenMissed, sql: targetOpen(false)},
		{cause: CauseRestrict, sql: `UPDATE hosting_app_target_intervals i SET restricted=true
 WHERE i.tenant_id=$1 AND i.sandbox_id=$2 AND NOT i.restricted
 AND EXISTS (SELECT 1 FROM sandbox_app_private_machines m WHERE m.sandbox_id=i.sandbox_id AND m.incarnation=i.incarnation)`},
	}
}

var (
	machineRepairs = append(placementRepairs("i.sandbox_id=$2", "l.sandbox_id=$2"), targetRepairs()...)
	productRepairs = placementRepairs("i.sandbox_id IS NULL AND i.placement_id=ANY($2::uuid[])",
		"l.sandbox_id IS NULL AND l.placement_id=ANY($2::uuid[])")
)

const machineCandidates = `SELECT sandbox_id FROM (
 SELECT sandbox_id FROM hosting_placement_intervals WHERE tenant_id=$1 AND valid_until IS NULL AND sandbox_id IS NOT NULL
 UNION SELECT sandbox_id FROM hosting_app_target_intervals WHERE tenant_id=$1 AND valid_until IS NULL
 UNION SELECT l.sandbox_id FROM (` + "%[1]s" + `) l WHERE l.tenant_id=$1 AND l.sandbox_id IS NOT NULL
 UNION SELECT l.sandbox_id FROM (` + "%[2]s" + `) l WHERE l.tenant_id=$1
) c WHERE sandbox_id>$2 ORDER BY sandbox_id LIMIT $3`

const productCandidates = `SELECT placement_id::text FROM (
 SELECT placement_id FROM hosting_placement_intervals WHERE tenant_id=$1 AND valid_until IS NULL AND sandbox_id IS NULL
 UNION SELECT l.placement_id FROM (` + "%[1]s" + `) l WHERE l.tenant_id=$1 AND l.sandbox_id IS NULL
) c WHERE placement_id::text>$2 ORDER BY 1 LIMIT $3`

var (
	machineCandidatesSQL = fmt.Sprintf(machineCandidates, livePlacements, liveTargets)
	productCandidatesSQL = fmt.Sprintf(productCandidates, livePlacements)
)

// Reconcile runs one bounded pass for one listed tenant. The election is
// held on its own connection for the whole pass, and that connection does
// nothing else; every repair runs in its own short transaction.
func (s *Service) Reconcile(ctx context.Context, tenant string) (Pass, error) {
	if !s.EnabledFor(tenant) {
		return Pass{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	conn, err := s.db.Connx(ctx)
	if err != nil {
		return Pass{}, err
	}
	defer conn.Close()
	election, err := conn.BeginTxx(ctx, nil)
	if err != nil {
		return Pass{}, err
	}
	defer election.Rollback()
	var won bool
	if err = election.QueryRowContext(ctx, electionSQL, tenant).Scan(&won); err != nil || !won {
		return Pass{}, err
	}
	p := Pass{Won: true}
	cur := s.cursor(tenant)

	var ids []string
	if err = s.db.SelectContext(ctx, &ids, productCandidatesSQL, tenant, cur.placement, productsPage); err != nil {
		return p, err
	}
	if len(ids) > 0 {
		causes, err := s.repairTx(ctx, tenant, nil, productRepairs, pq.Array(ids))
		switch {
		case errors.Is(err, errBusy):
			p.Skipped++
		case err != nil:
			return p, err
		}
		p.add(causes)
	}
	cur.placement = nextCursor(ids, productsPage)

	ids = ids[:0]
	if err = s.db.SelectContext(ctx, &ids, machineCandidatesSQL, tenant, cur.machine, machinesPage); err != nil {
		return p, err
	}
	for _, id := range ids {
		causes, err := s.repairMachine(ctx, tenant, id)
		switch {
		case errors.Is(err, errBusy):
			p.Skipped++
		case err != nil:
			return p, err
		default:
			p.add(causes)
		}
	}
	cur.machine = nextCursor(ids, machinesPage)
	s.setCursor(tenant, cur)
	return p, s.measureBindings(ctx, tenant)
}

func nextCursor(ids []string, page int) string {
	if len(ids) < page {
		return ""
	}
	return ids[len(ids)-1]
}

var errBusy = errors.New("machine busy")

// repairMachine takes exactly one machine lock, without waiting.
func (s *Service) repairMachine(ctx context.Context, tenant, sandboxID string) (map[string]int, error) {
	lock := func(ctx context.Context, tx *sqlx.Tx) error {
		var ok bool
		if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1,hashtext($2))`, LockClass, sandboxID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errBusy
		}
		return nil
	}
	return s.repairTx(ctx, tenant, lock, machineRepairs, sandboxID)
}

func (s *Service) repairTx(ctx context.Context, tenant string, lock func(context.Context, *sqlx.Tx) error, stmts []repair, arg any) (map[string]int, error) {
	tx, err := s.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='250ms'"); err != nil {
		return nil, err
	}
	if lock != nil {
		if err = lock(ctx, tx); err != nil {
			return nil, err
		}
	}
	causes := map[string]int{}
	for _, q := range stmts {
		res, err := tx.ExecContext(ctx, q.sql, tenant, arg)
		if err != nil {
			// A writer holds a row of this page (a close takes no machine
			// lock). Yield within lock_timeout, well under deadlock_timeout,
			// so a deploy is never the victim, and retry next pass.
			if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && pg.Code == "55P03" {
				return nil, errBusy
			}
			return nil, err
		}
		if q.cause == "" {
			continue
		}
		n, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n > 0 {
			causes[q.cause] += int(n)
		}
	}
	return causes, tx.Commit()
}

func (s *Service) cursor(tenant string) cursor {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cursors[tenant]
}

func (s *Service) setCursor(tenant string, c cursor) {
	s.mu.Lock()
	s.cursors[tenant] = c
	s.mu.Unlock()
}

// measureBindings compares open Production machine intervals with open usage
// bindings. Read only: the ledger is billing truth and is never written here.
// Instances that have never recorded a binding are not measured.
func (s *Service) measureBindings(ctx context.Context, tenant string) error {
	var diff sql.NullInt64
	err := s.db.GetContext(ctx, &diff, `WITH iv AS (
 SELECT i.sandbox_id FROM hosting_placement_intervals i
 JOIN hosting_environments e ON e.tenant_id=i.tenant_id AND e.project_id=i.project_id AND e.id=i.environment_id AND e.kind='production'
 WHERE i.tenant_id=$1 AND i.valid_until IS NULL AND i.sandbox_id IS NOT NULL
 UNION
 SELECT t.sandbox_id FROM hosting_app_target_intervals t
 JOIN hosting_placement_intervals i ON i.tenant_id=t.tenant_id AND i.sandbox_id=t.origin_sandbox_id
  AND i.incarnation=t.origin_incarnation AND i.valid_until IS NULL
 JOIN hosting_environments e ON e.tenant_id=i.tenant_id AND e.project_id=i.project_id AND e.id=i.environment_id AND e.kind='production'
 WHERE t.tenant_id=$1 AND t.valid_until IS NULL
), b AS (
 SELECT sandbox_id FROM hosting_usage_bindings WHERE tenant_id=$1 AND valid_until IS NULL
)
SELECT CASE WHEN NOT EXISTS (SELECT 1 FROM hosting_usage_bindings WHERE tenant_id=$1) THEN NULL ELSE
 (SELECT count(*) FROM iv WHERE sandbox_id NOT IN (SELECT sandbox_id FROM b))
 + (SELECT count(*) FROM b WHERE sandbox_id NOT IN (SELECT sandbox_id FROM iv)) END`, tenant)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if diff.Valid {
		s.diffs[tenant] = diff.Int64
	} else {
		delete(s.diffs, tenant)
	}
	s.mu.Unlock()
	return nil
}

// BindingDifference is the last measured difference for one tenant. ok is
// false when the tenant has never recorded a usage binding.
func (s *Service) BindingDifference(tenant string) (diff int64, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	diff, ok = s.diffs[tenant]
	return diff, ok
}

// sweepIntervals removes intervals closed more than 90 days ago, bounded,
// on every install, whatever the scopes switch says: history is written by
// the triggers everywhere. It is the one statement here not scoped by
// tenant. It only deletes rows past retention, never reads them out, and
// applies the same age rule to every tenant.
func (s *Service) sweepIntervals(ctx context.Context) (int64, error) {
	var swept int64
	for _, table := range []string{"hosting_placement_intervals", "hosting_app_target_intervals"} {
		res, err := s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE ctid IN (
 SELECT ctid FROM `+table+` WHERE valid_until<now()-make_interval(days=>$1)
 LIMIT $2 FOR UPDATE SKIP LOCKED)`, retentionDays, sweepLimit)
		if err != nil {
			return swept, err
		}
		n, _ := res.RowsAffected()
		swept += n
	}
	s.swept.Add(uint64(swept))
	return swept, nil
}
