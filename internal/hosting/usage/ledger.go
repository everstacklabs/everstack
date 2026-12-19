// Package usage records observed Hosting consumption. It never opens or
// settles a sandbox meter, changes a plan, or posts a payment.
package usage

import (
	"context"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/pricing"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/jmoiron/sqlx"
)

const (
	pageSize    = 200
	queueSize   = 1024
	cadence     = time.Minute
	maxSilence  = 3 * cadence
	monthLayout = "2006-01"
)

var (
	_ projects.MembershipHook    = (*Ledger)(nil)
	_ apps.ReleaseObserver       = (*Ledger)(nil)
	_ sandbox.AllocationObserver = (*Ledger)(nil)
)

// Ledger is shared by the project writer, release controller, sandbox
// manager and worker. No mutable request or authorization state is cached.
type Ledger struct {
	db                 *sqlx.DB
	instances          projects.Instances
	prices             *pricing.Cache
	machines           Machines
	queues             map[string]*proofQueue
	wake               chan struct{}
	failures           atomic.Uint64
	dropped            atomic.Uint64
	pricesUnavailable  atomic.Uint64
	networkUnavailable atomic.Uint64
	invalidShapes      atomic.Uint64
	invalidCharges     atomic.Uint64
	incompleteBuilds   atomic.Uint64
	unverified         atomic.Uint64
	interrupted        atomic.Uint64
	expired            atomic.Uint64
}

// Machines resolves machine visibility for one verified reader, with the
// same rules as the existing CanAccessMachine check. AllMachines runs before
// the read snapshot opens and may use any pool. PrivateMachines runs inside
// the snapshot, through q, and returns the IDs a reader without the
// tenant-wide grant must not see. Its error fails the read.
type Machines interface {
	AllMachines(ctx context.Context, tenant string) bool
	PrivateMachines(ctx context.Context, q sqlx.QueryerContext, ids []string) (map[string]bool, error)
}

// New takes the exact intersection of the usage and Hosting gates.
// Machines is required only for reads.
func New(db *sqlx.DB, instances projects.Instances, prices *pricing.Cache, machines Machines) *Ledger {
	l := &Ledger{db: db, instances: maps.Clone(instances), prices: prices, machines: machines,
		queues: make(map[string]*proofQueue), wake: make(chan struct{}, 1)}
	for _, tenant := range instances.IDs() {
		if tenant != "" {
			l.queues[tenant] = &proofQueue{}
		}
	}
	return l
}

// Attach completes a ledger that New made for collection only, so the
// gateway can queue sandbox settlements before prices and machine
// visibility exist. Call it once, before Run and before any read is served.
func (l *Ledger) Attach(prices *pricing.Cache, machines Machines) {
	l.prices, l.machines = prices, machines
}

func (l *Ledger) enabled(tenant string) bool {
	return l != nil && l.db != nil && l.instances.Contains(tenant)
}

// ObservesTenant lets the project writer, release controller and sandbox
// manager skip every tenant outside the usage list before any SQL runs.
func (l *Ledger) ObservesTenant(tenant string) bool {
	return l.enabled(tenant)
}

// FullView reports whether this reader may see every row a read can hold:
// read leaves out removed machines without Production access, and private
// ones without the tenant-wide machine grant. It looks at rights only.
func (l *Ledger) FullView(ctx context.Context, tenant string) bool {
	return l.enabled(tenant) && l.machines != nil && projects.Access(ctx, tenant).Production && l.machines.AllMachines(ctx, tenant)
}

// Counters are process totals. Never put customer or resource identifiers
// in metric labels or in observer errors.
func (l *Ledger) Counters() (failed, dropped uint64) {
	return l.failures.Load(), l.dropped.Load()
}

// Stats gives gateway instrumentation fixed, customer-free counters.
// Each observation counts once per attempted pass, including retries.
type Stats struct {
	Failures, DroppedProofs, ExpiredProofs          uint64
	PricesUnavailable, NetworkUnavailable           uint64
	InvalidShapes, InvalidCharges, IncompleteBuilds uint64
	UnverifiedMemberships, InterruptedScans         uint64
}

func (l *Ledger) Stats() Stats {
	return Stats{
		Failures: l.failures.Load(), DroppedProofs: l.dropped.Load(), ExpiredProofs: l.expired.Load(),
		PricesUnavailable: l.pricesUnavailable.Load(), NetworkUnavailable: l.networkUnavailable.Load(),
		InvalidShapes: l.invalidShapes.Load(), InvalidCharges: l.invalidCharges.Load(),
		IncompleteBuilds: l.incompleteBuilds.Load(), UnverifiedMemberships: l.unverified.Load(),
		InterruptedScans: l.interrupted.Load(),
	}
}

// Never hold this mutex across I/O. A failed or ambiguous commit keeps
// the same prefix for idempotent replay by the next elected transaction.
type proofQueue struct {
	running atomic.Bool
	mu      sync.Mutex
	proofs  []sandbox.AllocationProof
	lost    uint64
}

func (l *Ledger) ObserveAllocation(p sandbox.AllocationProof) {
	if !l.enabled(p.InstanceID) || p.MeterTenantID == "" || p.SandboxID == "" || p.Incarnation == "" ||
		p.Start.IsZero() || !p.End.After(p.Start) {
		return
	}
	q := l.queues[p.InstanceID]
	q.mu.Lock()
	if len(q.proofs) == queueSize {
		q.lost++
		l.dropped.Add(1)
	} else {
		q.proofs = append(q.proofs, p)
	}
	q.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (q *proofQueue) page() ([]sandbox.AllocationProof, uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := min(len(q.proofs), pageSize)
	return append([]sandbox.AllocationProof(nil), q.proofs[:n]...), q.lost
}

func (q *proofQueue) ack(n int, lost uint64) {
	q.mu.Lock()
	defer q.mu.Unlock()
	clear(q.proofs[:n])
	q.proofs = q.proofs[n:]
	q.lost -= lost
}

func (q *proofQueue) pending() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.proofs) != 0 || q.lost != 0
}

func monthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// Each cut is measured from the start of the physical allocation. Rounding
// individual slices would create extra seconds at moves and at UTC midnight.
func startedSeconds(start, at time.Time) int64 {
	if !at.After(start) {
		return 0
	}
	return int64((at.Sub(start)-1)/time.Second) + 1
}

func splitMonths(from, until time.Time, emit func(month, start, end time.Time)) {
	for from.Before(until) {
		m := monthStart(from)
		end := earlier(m.AddDate(0, 1, 0), until)
		emit(m, from.UTC(), end.UTC())
		from = end
	}
}
