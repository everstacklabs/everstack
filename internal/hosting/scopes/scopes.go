// Package scopes keeps the placement history behind scoped reads and turns a
// project, environment or resource scope into its members. Placement history
// is written by row triggers (hosting_placement_intervals migration) and
// repaired here. It never writes the usage ledger: hosting_usage_bindings
// stays the source of money, these intervals the source of membership.
package scopes

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/jackc/pgx/v5/pgconn"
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
	sweepEvery    = time.Hour
)

// electionSQL elects one reconciler per tenant across gateways.
const electionSQL = `SELECT pg_try_advisory_xact_lock(hashtextextended('hosting-scopes/'||$1,0))`

// Service is shared by the resolver, the reconciler and the rollup worker.
// It holds no per-request or authorization state.
type Service struct {
	db        *sqlx.DB
	instances projects.Instances
	store     *projects.Store

	// deployments is the Deployments nav set; rulesLive lets R1 order the
	// entry instead of running in shadow. Set once before serving.
	deployments projects.Instances
	rulesLive   bool
	// pages is the project and thing pages set, inside deployments.
	pages projects.Instances
	// personal is the Pinned and Recent set, inside deployments.
	personal projects.Instances
	machines Machines

	mu       sync.Mutex
	cursors  map[string]cursor
	diffs    map[string]int64
	shadowed map[string]time.Time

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
// BindingDifference is the sum over measured instances of the last measured
// difference between open Production machine intervals and open usage
// bindings. It is a metric only; nothing repairs the ledger from it.
type Stats struct {
	Repairs, Skips, Failures, Swept uint64
	BindingDifference               int64
	BindingMeasured                 int
}

func (s *Service) Stats() Stats {
	st := Stats{Repairs: s.repairs.Load(), Skips: s.skips.Load(), Failures: s.failures.Load(), Swept: s.swept.Load()}
	s.mu.Lock()
	for _, d := range s.diffs {
		st.BindingDifference += d
		st.BindingMeasured++
	}
	s.mu.Unlock()
	return st
}

// passReport is one tenant-free summary of a pass over every listed instance.
type passReport struct {
	tenants, won, skips, failures int
	causes                        map[string]int
	classes                       map[string]struct{}
	swept                         int64
}

func (r *passReport) fail(err error) {
	r.failures++
	r.classes[errorClass(err)] = struct{}{}
}

// errorClass names an error without its text, which can carry identifiers.
func errorClass(err error) string {
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &pg):
		return "sqlstate_" + pg.Code
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "other"
	}
}

// log writes one INFO line per pass: repairs by cause, normal causes
// separate from drift, skips, failures by class and the binding difference.
// No tenant ids, no resource ids, no error text.
func (r *passReport) log(st Stats) {
	drift, normal := 0, 0
	args := []any{"instances", r.tenants, "won", r.won}
	for _, cause := range Causes {
		n := r.causes[cause]
		if NormalCause(cause) {
			normal += n
		} else {
			drift += n
		}
		args = append(args, "repairs_"+cause, n)
	}
	classes := make([]string, 0, len(r.classes))
	for c := range r.classes {
		classes = append(classes, c)
	}
	slices.Sort(classes)
	args = append(args, "repairs_drift", drift, "repairs_normal", normal, "skips", r.skips,
		"failures", r.failures, "failure_classes", strings.Join(classes, ","),
		"binding_difference", st.BindingDifference, "binding_measured", st.BindingMeasured, "swept", r.swept)
	slog.Info("hosting scopes: reconciler pass", args...)
}

// Run reconciles and rolls up every listed instance every five minutes, and
// sweeps expired history hourly, until ctx ends. With an empty set it only
// sweeps: the triggers write history on every install.
func (s *Service) Run(ctx context.Context) {
	if s == nil || s.db == nil {
		return
	}
	tenants := s.instances.IDs()
	var lastSweep time.Time
	pass := func() {
		r := passReport{tenants: len(tenants), causes: map[string]int{}, classes: map[string]struct{}{}}
		for _, tenant := range tenants {
			if ctx.Err() != nil {
				return
			}
			p, err := s.Reconcile(ctx, tenant)
			if p.Won {
				r.won++
			}
			r.skips += p.Skipped
			for cause, n := range p.Causes {
				r.causes[cause] += n
			}
			s.repairs.Add(uint64(p.Repairs))
			s.skips.Add(uint64(p.Skipped))
			if err != nil && ctx.Err() == nil {
				s.failures.Add(1)
				r.fail(err)
			}
			if err := s.Rollup(ctx, tenant); err != nil && ctx.Err() == nil {
				s.failures.Add(1)
				r.fail(err)
			}
		}
		if time.Since(lastSweep) >= sweepEvery && ctx.Err() == nil {
			n, err := s.sweepIntervals(ctx)
			r.swept = n
			if err != nil && ctx.Err() == nil {
				s.failures.Add(1)
				r.fail(err)
			} else {
				lastSweep = time.Now()
			}
		}
		if len(tenants) > 0 && ctx.Err() == nil {
			r.log(s.Stats())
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
