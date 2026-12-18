package projects

import (
	"context"
	"errors"
	"slices"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

var ErrLockOrder = errors.New("hosting lock order violation")

// LockStep is the acquisition order for new multi-resource transactions.
// Skip unused steps. Within a step, acquire rows by ID in the order below.
type LockStep int

const (
	StepReceipt   LockStep = iota + 1 // tenant and request
	StepAdmission                     // instance admission advisories
	StepGrouping                      // shared for deployments, exclusive for edits
	StepProjects
	StepPools       // database pool, instance, then organization concurrency
	StepMachines    // machines, then apps and releases
	StepSettings    // settings, then registry credentials
	StepServices    // database services, then buckets
	StepPush        // source, rule, then run
	StepPreviewPlan // targets, holds, then attempts
)

// Locks tracks one caller-owned transaction for one authorized instance.
// Use one tracker throughout, calling Enter before taking domain-specific
// locks. Recheck permissions and bindings in fresh statements after waits.
type Locks struct {
	tx     *sqlx.Tx
	tenant string
	last   LockStep
}

func NewLocks(tx *sqlx.Tx, tenant string) *Locks {
	return &Locks{tx: tx, tenant: tenant}
}

// Enter permits multiple locks in a step. The caller owns their sub-order.
func (l *Locks) Enter(step LockStep) error {
	if step < StepReceipt || step > StepPreviewPlan || step < l.last {
		return ErrLockOrder
	}
	l.last = step
	return nil
}

// Grouping shares the lock keys used by project edits and deployments.
// Choose the strongest required mode up front to avoid lock upgrades.
func (l *Locks) Grouping(ctx context.Context, exclusive bool) error {
	if err := l.Enter(StepGrouping); err != nil {
		return err
	}
	if l.tx == nil || !validID(l.tenant) {
		return ErrInvalid
	}
	if _, err := l.tx.ExecContext(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
		return storeError(err)
	}
	query := lockDeployment
	if exclusive {
		query = lockGrouping
	}
	_, err := l.tx.ExecContext(ctx, query, l.tenant)
	return storeError(err)
}

// Projects locks all requested project rows. Supply the whole set at once.
func (l *Locks) Projects(ctx context.Context, ids ...string) error {
	return l.rows(ctx, StepProjects, ids, true, `SELECT id FROM hosting_projects
 WHERE tenant_id=$1 AND id=ANY($2::text[]) ORDER BY id FOR UPDATE`)
}

// Machines uses the same effective instance as lockDeploymentPool. Optional
// rows that are missing or foreign are skipped. This grants no machine access.
func (l *Locks) Machines(ctx context.Context, ids []string, requireAll bool) error {
	return l.rows(ctx, StepMachines, ids, requireAll, `SELECT id FROM sandbox_instances
 WHERE COALESCE(NULLIF(instance_id,''),tenant_id)=$1 AND id=ANY($2::text[]) ORDER BY id FOR UPDATE`)
}

func (l *Locks) rows(ctx context.Context, step LockStep, ids []string, requireAll bool, query string) error {
	if err := l.Enter(step); err != nil {
		return err
	}
	if l.tx == nil || !validID(l.tenant) {
		return ErrInvalid
	}
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if !validID(id) {
			return ErrInvalid
		}
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	var locked []string
	if err := l.tx.SelectContext(ctx, &locked, query, l.tenant, pq.Array(ids)); err != nil {
		return storeError(err)
	}
	if requireAll && len(locked) != len(ids) {
		return ErrNotFound
	}
	return nil
}
