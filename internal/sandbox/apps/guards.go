package apps

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/everstacklabs/everstack/internal/hosting/registry"
	"github.com/jmoiron/sqlx"
)

type ReleaseCheck struct {
	Tenant, Origin, Label, Placement string
	Action                           ReleaseAction
	Keys                             []string
}

// ReleaseGuard runs after the existing authorization and resource checks,
// while the submission still owns the app row. It may only veto the insert.
type ReleaseGuard func(ctx context.Context, tx *sqlx.Tx, c ReleaseCheck) error

type releaseGuard struct {
	name  string
	check ReleaseGuard
}
type ReleaseGuards struct {
	wiring registry.Wiring
	guards []releaseGuard
}

func (r *ReleaseGuards) Add(name string, f ReleaseGuard) {
	r.wiring.Register(func() {
		if name == "" || f == nil || slices.ContainsFunc(r.guards, func(g releaseGuard) bool { return g.name == name }) {
			panic("hosting: invalid or duplicate release guard")
		}
		r.guards = append(r.guards, releaseGuard{name, f})
	})
}

// Use the exact current origin incarnation, never a request placement or an
// app label alone. An unplaced release has an empty placement.
func releasePlacement(ctx context.Context, q sqlx.QueryerContext, tenant, label, origin string) (string, error) {
	var placement string
	err := sqlx.GetContext(ctx, q, &placement, `SELECT h.placement_id::text FROM sandbox_apps a JOIN sandbox_instances s ON `+sameApp+`
 JOIN hosting_placements h ON h.tenant_id=a.tenant_id AND h.sandbox_id=a.sandbox_id AND h.incarnation=a.incarnation
 WHERE a.tenant_id=$1 AND a.label=$2 AND a.sandbox_id=$3`, tenant, label, origin)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return placement, err
}

func (s *Service) checkRelease(ctx context.Context, tx *sqlx.Tx, q *releaseSubmission, cfg spec) error {
	if err := s.SpecKeys.validatePending(cfg); err != nil {
		return err
	}
	s.ReleaseGuards.wiring.Freeze()
	if !s.Projects.EnabledFor(q.tenant) {
		return nil
	}
	if s.ScaleOverrides != nil && !cfg.Worker {
		minimum, overridden, err := s.ScaleOverrides.MinimumOverride(ctx, tx, q.tenant, q.deployment.Label)
		if err != nil {
			return err
		}
		if overridden && minimum != cfg.Minimum {
			return ErrScaleOverridden
		}
	}
	if len(s.ReleaseGuards.guards) == 0 && !s.observing(q.tenant) {
		return nil
	}
	action := q.request.action
	if action == "" {
		action = ActionDeploy
	}
	c := ReleaseCheck{Tenant: q.tenant, Origin: q.origin, Label: q.deployment.Label, Action: action}
	if len(s.ReleaseGuards.guards) > 0 {
		placement, err := releasePlacement(ctx, tx, c.Tenant, c.Label, c.Origin)
		if err != nil {
			return err
		}
		c.Placement = placement
	}
	for _, key := range s.SpecKeys.names() {
		if raw, _ := cfg.extension(key); len(raw) > 0 {
			c.Keys = append(c.Keys, key)
		}
	}
	for _, g := range s.ReleaseGuards.guards {
		check := c
		check.Keys = slices.Clone(c.Keys)
		if err := g.check(ctx, tx, check); err != nil {
			return err
		}
	}
	q.event = ReleaseEvent{Tenant: c.Tenant, Origin: c.Origin, Label: c.Label, Placement: c.Placement, ReleaseID: q.key, Action: action}
	return nil
}

type ScaleOverrides interface {
	MinimumOverride(ctx context.Context, tx *sqlx.Tx, tenant, label string) (int, bool, error)
}

var ErrScaleOverridden = errors.New("minimum instances are managed by a scale override")
