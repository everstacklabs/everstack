// Package pushauth binds a standing Production approval to one release phase.
// It never constructs a login or attaches credentials to a context.
package pushauth

import (
	"context"
	"maps"
	"slices"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/jmoiron/sqlx"
)

type Verdict uint8

const (
	Retry Verdict = iota
	Revoke
	Permit
)

// Approval identifies a platform membership. The saved role is audit data.
type Approval struct {
	Instance, Organization, User, Membership string
}

func verdict(a Approval, d entryaccess.Decision) Verdict {
	if !d.Known || d.Unavailable || (d.Mode != entryaccess.Enforce && d.Mode != entryaccess.Shadow) ||
		a.Instance == "" || a.Organization == "" || a.User == "" || !entryaccess.HumanPrincipal(a.User) ||
		d.InstanceID != a.Instance || d.OrgID != a.Organization || d.PlatformUserID != a.User || d.UserID != a.User {
		return Retry
	}
	if (d.Role != "owner" && d.Role != "admin") || !d.Perms.Has("sandboxes.write") {
		return Revoke
	}
	if d.MembershipID == "" {
		return Retry
	}
	if a.Membership != "" && d.MembershipID != a.Membership {
		return Revoke
	}
	return Permit
}

func read(ctx context.Context, db *sqlx.DB, a Approval) (entryaccess.Decision, Verdict) {
	if db == nil || ctx.Err() != nil || a.User == "" || a.Organization == "" || a.Instance == "" {
		return entryaccess.Decision{}, Retry
	}
	d := entryaccess.DecideMembership(ctx, db, a.User, entryaccess.Target{OrganizationID: a.Organization, InstanceID: a.Instance})
	return d, verdict(a, d)
}

// Check returns the two fields recorded at approval and the current verdict.
// It grants no access to any machine, secret, database or deployment.
func Check(ctx context.Context, db *sqlx.DB, a Approval) (membership, role string, result Verdict) {
	d, v := read(ctx, db, a)
	return d.MembershipID, d.Role, v
}

type Phase uint8

const (
	Admission Phase = iota + 1
	Checkout
	Promotion
)

// Release is derived from the locked rule, run and reviewed serving spec.
type Release struct {
	Rule, Run, Placement, Label, Origin string
	Revision                            int64
	Phase                               Phase
	Machines                            map[string]string // owned canonical ID to workspace incarnation
	Services                            []string
	Version                             string
	Port                                int
}

// PushAuthority is deliberately opaque. Only release-specific gates accept
// it. The phase context expires when the job leaves its locked section.
type PushAuthority struct {
	approval Approval
	release  Release
	decision entryaccess.Decision
	done     <-chan struct{}
}

func ForRelease(ctx context.Context, db *sqlx.DB, a Approval, r Release) (*PushAuthority, Verdict) {
	if ctx.Done() == nil || a.Membership == "" || r.Rule == "" || r.Revision <= 0 || r.Run == "" ||
		r.Placement == "" || r.Label == "" || r.Origin == "" || r.Machines[r.Origin] == "" ||
		r.Phase < Admission || r.Phase > Promotion || r.Port < 1024 || r.Port > 65535 || r.Port == 8080 {
		return nil, Retry
	}
	d, v := read(ctx, db, a)
	if v != Permit {
		return nil, v
	}
	r.Machines = maps.Clone(r.Machines)
	r.Services = slices.Clone(r.Services)
	return &PushAuthority{a, r, d, ctx.Done()}, Permit
}

func (p *PushAuthority) valid(tenant string) bool {
	if p == nil || p.done == nil || p.approval.Instance != tenant || verdict(p.approval, p.decision) != Permit {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *PushAuthority) Matches(tenant, rule string, rev int64, run string, phase Phase) bool {
	return p.valid(tenant) && p.release.Rule == rule && p.release.Revision == rev && p.release.Run == run && p.release.Phase == phase
}

func (p *PushAuthority) Publish(tenant, origin, placement string, peers []string, port int) bool {
	if !p.valid(tenant) || p.release.Origin != origin || p.release.Placement != placement || p.release.Port != port ||
		len(p.release.Machines) != len(peers)+1 {
		return false
	}
	seen := map[string]bool{origin: true}
	for _, peer := range peers {
		if seen[peer] || p.release.Machines[peer] == "" {
			return false
		}
		seen[peer] = true
	}
	return true
}

func (p *PushAuthority) Machine(tenant, id, incarnation string) bool {
	return p.valid(tenant) && incarnation != "" && p.release.Machines[id] == incarnation
}

func (p *PushAuthority) Variables(tenant, label, version string) bool {
	return p.valid(tenant) && p.release.Label == label && p.release.Version == version
}

func (p *PushAuthority) Database(tenant, label, version, id string) bool {
	return p.Variables(tenant, label, version) && id != "" && slices.Contains(p.release.Services, id)
}
