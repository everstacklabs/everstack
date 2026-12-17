// Package scopes keeps the placement history behind scoped reads and turns a
// project, environment or resource scope into its members. Placement history
// is written by row triggers (hosting_placement_intervals migration) and
// repaired here. It never writes the usage ledger: hosting_usage_bindings
// stays the source of money, these intervals the source of membership.
package scopes

import (
	"context"
	"log/slog"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/jmoiron/sqlx"
)

// LockClass is the int4 advisory lock class shared with the migration's
// triggers: pg_advisory_xact_lock(LockClass, hashtext(sandbox_id)). A machine
// open, a private marker and a reconciler repair of one machine serialize on it.
const LockClass = 1213416272

const (
	cadence       = 5 * time.Minute
	machinesPage  = 200
	productsPage  = 500
	retentionDays = 90
	sweepLimit    = 1000
)

// electionSQL elects one reconciler per tenant across gateways.
const electionSQL = `SELECT pg_try_advisory_xact_lock(hashtextextended('hosting-scopes/'||$1,0))`

// Service is shared by the resolver, the reconciler and the rollup worker.
// It holds no per-request or authorization state.
type Service struct {
	db        *sqlx.DB
	instances projects.Instances
	store     *projects.Store

	mu      sync.Mutex
	cursors map[string]cursor
	diffs   map[string]int64

	repairs  atomic.Uint64
	skips    atomic.Uint64
	failures atomic.Uint64
	swept    atomic.Uint64
}

type cursor struct{ machine, placement string }

// New takes the exact scopes set. store gives the per-kind read checks and
// may be nil only where nothing is resolved (workers in tests).
func New(db *sqlx.DB, instances projects.Instances, store *projects.Store) *Service {
	return &Service{db: db, instances: maps.Clone(instances), store: store,
		cursors: make(map[string]cursor), diffs: make(map[string]int64)}
}

// EnabledFor is the exact scopes set. Any other tenant behaves as master.
func (s *Service) EnabledFor(tenant string) bool {
	return s != nil && s.db != nil && tenant != "" && s.instances.Contains(tenant)
}

// Stats are process totals, free of customer and resource identifiers.
// BindingDifference is the sum over listed instances of the last measured
// difference between open Production machine intervals and open usage
// bindings. It is a metric only; nothing repairs the ledger from it.
type Stats struct {
	Repairs, Skips, Failures, Swept uint64
	BindingDifference               int64
}

func (s *Service) Stats() Stats {
	st := Stats{Repairs: s.repairs.Load(), Skips: s.skips.Load(), Failures: s.failures.Load(), Swept: s.swept.Load()}
	s.mu.Lock()
	for _, d := range s.diffs {
		st.BindingDifference += d
	}
	s.mu.Unlock()
	return st
}

// Run reconciles, rolls up and sweeps every listed instance every five
// minutes until ctx ends. An empty set returns at once.
func (s *Service) Run(ctx context.Context) {
	if s == nil || s.db == nil || len(s.instances) == 0 {
		return
	}
	tenants := s.instances.IDs()
	pass := func() {
		for _, tenant := range tenants {
			if ctx.Err() != nil {
				return
			}
			before := s.repairs.Load()
			if _, err := s.Reconcile(ctx, tenant); err != nil && ctx.Err() == nil {
				s.failures.Add(1)
				slog.Warn("hosting scopes: reconcile pass failed and will retry")
			}
			if n := s.repairs.Load() - before; n > 0 {
				slog.Warn("hosting scopes: reconciler repaired placement history", "repairs", n)
			}
			if err := s.Rollup(ctx, tenant); err != nil && ctx.Err() == nil {
				s.failures.Add(1)
				slog.Warn("hosting scopes: series rollup failed and will retry")
			}
		}
	}
	ticker := time.NewTicker(cadence)
	defer ticker.Stop()
	pass()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pass()
		}
	}
}
