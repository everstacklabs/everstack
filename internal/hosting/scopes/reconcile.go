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
type Pass struct {
	Won              bool
	Repairs, Skipped int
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

// repair is one statement of a repair transaction. Only statements that
// close, open or restrict count as repairs; advancing verified_through does not.
type repair struct {
	sql    string
	counts bool
}

// placementRepairs builds the statements for one page of placement
// intervals. onI selects the page on intervals i, onL on live rows l.
func placementRepairs(onI, onL string) []repair {
	live := `SELECT 1 FROM (` + livePlacements + `) l WHERE l.tenant_id=$1 AND ` + placementIdentity
	return []repair{
		{sql: `UPDATE hosting_placement_intervals i SET verified_through=GREATEST(i.verified_through,now())
 WHERE i.tenant_id=$1 AND ` + onI + ` AND i.valid_until IS NULL AND EXISTS (` + live + `)`},
		{counts: true, sql: `UPDATE hosting_placement_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.tenant_id=$1 AND ` + onI + ` AND i.valid_until IS NULL AND NOT EXISTS (` + live + `)`},
		{counts: true, sql: `INSERT INTO hosting_placement_intervals (tenant_id,placement_id,project_id,environment_id,
 component_id,kind,resource_id,sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through,uncertain)
 SELECT l.tenant_id,l.placement_id,l.project_id,l.environment_id,l.component_id,l.kind,l.resource_id,
 l.sandbox_id,l.incarnation,l.machine_tenant,
 l.sandbox_id IS NOT NULL AND hosting_interval_restricted(l.sandbox_id,l.incarnation),now(),now(),true
 FROM (` + livePlacements + `) l WHERE l.tenant_id=$1 AND ` + onL + `
 AND NOT EXISTS (SELECT 1 FROM hosting_placement_intervals i WHERE i.tenant_id=$1 AND i.valid_until IS NULL AND ` + placementIdentity + `)
 ON CONFLICT (tenant_id,placement_id) WHERE valid_until IS NULL DO NOTHING`},
		{counts: true, sql: `UPDATE hosting_placement_intervals i SET restricted=true
 WHERE i.tenant_id=$1 AND ` + onI + ` AND i.sandbox_id IS NOT NULL AND NOT i.restricted
 AND EXISTS (SELECT 1 FROM sandbox_app_private_machines m WHERE m.sandbox_id=i.sandbox_id AND m.incarnation=i.incarnation)`},
	}
}

// targetRepairs builds the statements for the target intervals of machine $2.
func targetRepairs() []repair {
	live := `SELECT 1 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND ` + targetIdentity
	return []repair{
		{sql: `UPDATE hosting_app_target_intervals i SET verified_through=GREATEST(i.verified_through,now())
 WHERE i.tenant_id=$1 AND i.sandbox_id=$2 AND i.valid_until IS NULL AND EXISTS (` + live + `)`},
		{counts: true, sql: `UPDATE hosting_app_target_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.tenant_id=$1 AND i.sandbox_id=$2 AND i.valid_until IS NULL AND NOT EXISTS (` + live + `)`},
		// A stale pool of a former owner: the machine is live for $1 now, so
		// no other tenant can still be serving from it. This only clips, as
		// the target trigger does when it opens over a stale row.
		{counts: true, sql: `UPDATE hosting_app_target_intervals i SET valid_until=i.verified_through,uncertain=true
 WHERE i.sandbox_id=$2 AND i.tenant_id<>$1 AND i.valid_until IS NULL
 AND EXISTS (SELECT 1 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND l.sandbox_id=$2)`},
		{counts: true, sql: `INSERT INTO hosting_app_target_intervals (tenant_id,origin_sandbox_id,origin_incarnation,
 release_id,position,sandbox_id,incarnation,machine_tenant,restricted,valid_from,verified_through,uncertain)
 SELECT l.tenant_id,l.origin_sandbox_id,l.origin_incarnation,l.release_id,l.position,l.sandbox_id,l.incarnation,
 l.machine_tenant,hosting_interval_restricted(l.sandbox_id,l.incarnation),now(),now(),true
 FROM (` + liveTargets + `) l WHERE l.tenant_id=$1 AND l.sandbox_id=$2
 AND NOT EXISTS (SELECT 1 FROM hosting_app_target_intervals i WHERE i.tenant_id=$1 AND i.valid_until IS NULL AND ` + targetIdentity + `)
 ON CONFLICT (sandbox_id) WHERE valid_until IS NULL DO NOTHING`},
		{counts: true, sql: `UPDATE hosting_app_target_intervals i SET restricted=true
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
		n, err := s.repairTx(ctx, tenant, nil, productRepairs, pq.Array(ids))
		switch {
		case errors.Is(err, errBusy):
			p.Skipped++
			s.skips.Add(1)
		case err != nil:
			return p, err
		}
		p.Repairs += n
	}
	cur.placement = nextCursor(ids, productsPage)

	ids = ids[:0]
	if err = s.db.SelectContext(ctx, &ids, machineCandidatesSQL, tenant, cur.machine, machinesPage); err != nil {
		return p, err
	}
	for _, id := range ids {
		n, err := s.repairMachine(ctx, tenant, id)
		switch {
		case errors.Is(err, errBusy):
			p.Skipped++
			s.skips.Add(1)
		case err != nil:
			return p, err
		default:
			p.Repairs += n
		}
	}
	cur.machine = nextCursor(ids, machinesPage)
	s.setCursor(tenant, cur)
	s.repairs.Add(uint64(p.Repairs))

	if err = s.measureBindings(ctx, tenant); err != nil {
		return p, err
	}
	return p, s.sweepIntervals(ctx, tenant)
}

func nextCursor(ids []string, page int) string {
	if len(ids) < page {
		return ""
	}
	return ids[len(ids)-1]
}

var errBusy = errors.New("machine busy")

// repairMachine takes exactly one machine lock, without waiting.
func (s *Service) repairMachine(ctx context.Context, tenant, sandboxID string) (int, error) {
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

func (s *Service) repairTx(ctx context.Context, tenant string, lock func(context.Context, *sqlx.Tx) error, stmts []repair, arg any) (int, error) {
	tx, err := s.db.BeginTxx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='250ms'"); err != nil {
		return 0, err
	}
	if lock != nil {
		if err = lock(ctx, tx); err != nil {
			return 0, err
		}
	}
	repairs := 0
	for _, q := range stmts {
		res, err := tx.ExecContext(ctx, q.sql, tenant, arg)
		if err != nil {
			// A writer holds a row of this page (a close takes no machine
			// lock). Yield within lock_timeout, well under deadlock_timeout,
			// so a deploy is never the victim, and retry next pass.
			if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && pg.Code == "55P03" {
				return 0, errBusy
			}
			return 0, err
		}
		if !q.counts {
			continue
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		repairs += int(n)
	}
	return repairs, tx.Commit()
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
	s.diffs[tenant] = diff.Int64
	s.mu.Unlock()
	return nil
}

// BindingDifference is the last measured difference for one tenant.
func (s *Service) BindingDifference(tenant string) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.diffs[tenant]
}

// sweepIntervals removes intervals closed more than 90 days ago, bounded.
func (s *Service) sweepIntervals(ctx context.Context, tenant string) error {
	for _, table := range []string{"hosting_placement_intervals", "hosting_app_target_intervals"} {
		res, err := s.db.ExecContext(ctx, `DELETE FROM `+table+` WHERE tenant_id=$1 AND ctid IN (
 SELECT ctid FROM `+table+` WHERE tenant_id=$1 AND valid_until<now()-make_interval(days=>$2)
 LIMIT $3 FOR UPDATE SKIP LOCKED)`, tenant, retentionDays, sweepLimit)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		s.swept.Add(uint64(n))
	}
	return nil
}
