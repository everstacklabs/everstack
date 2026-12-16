package projects

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/everstacklabs/everstack/internal/hosting/registry"
	"github.com/jmoiron/sqlx"
)

type MachineOp int

const (
	MachineWrite MachineOp = iota + 1
	MachineDestroy
	MachineSession
	MachineWorkload
)

// MachineGuard may veto an already authorized operation. The transaction is
// the caller's, or a read-only transaction for a preflight check. IDs are the
// tenant's resolved targets, including indirect session and workload targets.
type MachineGuard func(ctx context.Context, q *sql.Tx, tenant string, ids []string, op MachineOp) error

type RemovalCheck struct {
	Tenant, Project, Environment, Component string
	WholeProject                            bool
}

// Conflict contains only public, user-facing information.
type Conflict struct{ Code, Message string }

func (c *Conflict) Error() string { return c.Message }

type RemovalGuard func(ctx context.Context, tx *sqlx.Tx, c RemovalCheck) (*Conflict, error)
type EnvironmentWrite func(p Permissions) bool

type machineGuard struct {
	name  string
	check MachineGuard
}
type removalGuard struct {
	order int
	code  string
	check RemovalGuard
}

type Guards struct {
	wiring       registry.Wiring
	machines     []machineGuard
	removals     []removalGuard
	environments map[string]EnvironmentWrite
}

func (g *Guards) Freeze() { g.wiring.Freeze() }

func (g *Guards) Machine(name string, f MachineGuard) {
	g.wiring.Register(func() {
		if !validID(name) || f == nil || slices.ContainsFunc(g.machines, func(m machineGuard) bool { return m.name == name }) {
			panic("hosting: invalid or duplicate machine guard")
		}
		g.machines = append(g.machines, machineGuard{name, f})
	})
}

// Removal order is independent of startup order. The assigned positions are
// 10 settings, 20 images, 30 plans, 40 networking, 50 buckets, 60 previews.
func (g *Guards) Removal(order int, code string, f RemovalGuard) {
	g.wiring.Register(func() {
		if order <= 0 || !validID(code) || f == nil || slices.ContainsFunc(g.removals, func(r removalGuard) bool { return r.order == order || r.code == code }) {
			panic("hosting: invalid or duplicate removal guard")
		}
		g.removals = append(g.removals, removalGuard{order, code, f})
		slices.SortFunc(g.removals, func(a, b removalGuard) int { return cmp.Compare(a.order, b.order) })
	})
}

func (g *Guards) EnvironmentKind(kind string, write EnvironmentWrite) {
	g.wiring.Register(func() {
		if !validID(kind) || kind == "production" || write == nil || g.environments[kind] != nil {
			panic("hosting: invalid or duplicate environment policy")
		}
		if g.environments == nil {
			g.environments = make(map[string]EnvironmentWrite)
		}
		g.environments[kind] = write
	})
}

// Production is built in, including for a zero-value registry. An extension
// can only narrow a verified user's existing write permission.
func (s *Store) CanWriteEnvironment(ctx context.Context, tenant, kind string) bool {
	if s.For(tenant) == nil || ctx.Value(denyProductionKey{}) == true {
		return false
	}
	s.Guards.Freeze()
	p := Access(ctx, tenant)
	if kind == "production" {
		return p.Production
	}
	write := s.Guards.environments[kind]
	return p.Write && write != nil && write(p)
}

func (s *Store) checkRemoval(ctx context.Context, tx *sqlx.Tx, in Removal, c RemovalCheck) error {
	s.Guards.Freeze()
	// Single-component removal already owns its row. Project deletion must
	// also lock the affected components before owner-specific predicates.
	if c.WholeProject && len(s.Guards.removals) != 0 {
		if _, err := tx.ExecContext(ctx, `SELECT id FROM hosting_components WHERE tenant_id=$1 AND project_id=$2 ORDER BY id FOR UPDATE`, c.Tenant, c.Project); err != nil {
			return err
		}
	}
	for _, g := range s.Guards.removals {
		conflict, err := g.check(ctx, tx, c)
		if err != nil {
			return err
		}
		if conflict != nil {
			if conflict.Code != "" && conflict.Code != g.code {
				return errAccessUnavailable
			}
			return &Conflict{Code: g.code, Message: conflict.Message}
		}
	}
	return in.confirm(ctx, tx, c.Tenant, c.Project, c.Component)
}
