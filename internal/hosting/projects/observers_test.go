package projects

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

type membershipHookFunc func(context.Context, *sqlx.Tx, time.Time, MembershipChange) error

func (f membershipHookFunc) ChangeTx(ctx context.Context, tx *sqlx.Tx, at time.Time, c MembershipChange) error {
	return f(ctx, tx, at, c)
}

func TestMembershipHookSavepoints(t *testing.T) {
	s, p, in := groupingFixture(t)
	ctx := t.Context()
	// No SQL, even a savepoint, before an observer is installed.
	s.MembershipTx(ctx, nil, MembershipChange{Tenant: "one"})
	pgscratch.MustExec(t, s.DB, `CREATE TABLE hook_probes (kind text NOT NULL)`)
	var seen []MembershipChange
	var timestamp time.Time
	type requestKey struct{}
	ctx = context.WithValue(ctx, requestKey{}, "private request state")
	s.Membership = []MembershipHook{
		membershipHookFunc(func(ctx context.Context, tx *sqlx.Tx, at time.Time, c MembershipChange) error {
			require.Nil(t, ctx.Value(requestKey{}))
			_, err := tx.ExecContext(ctx, "INSERT INTO hook_probes VALUES('aborted')")
			require.NoError(t, err)
			panic("private observer diagnostic")
		}),
		membershipHookFunc(func(ctx context.Context, tx *sqlx.Tx, at time.Time, c MembershipChange) error {
			timestamp = at
			if len(c.Machines) != 0 {
				c.Machines[0].ID = "not-the-origin"
			}
			_, err := tx.ExecContext(ctx, "INSERT INTO hook_probes VALUES('partial')")
			require.NoError(t, err)
			return errors.New("metering unavailable")
		}),
		membershipHookFunc(func(ctx context.Context, tx *sqlx.Tx, at time.Time, c MembershipChange) error {
			_, err := tx.ExecContext(ctx, "SELECT 1/0")
			require.Error(t, err)
			return err
		}),
		membershipHookFunc(func(ctx context.Context, tx *sqlx.Tx, at time.Time, c MembershipChange) error {
			var expected time.Time
			require.NoError(t, tx.GetContext(ctx, &expected, "SELECT transaction_timestamp()"))
			require.True(t, expected.Equal(at))
			require.True(t, timestamp.Equal(at))
			seen = append(seen, c)
			_, err := tx.ExecContext(ctx, "INSERT INTO hook_probes VALUES($1)", c.Kind)
			return err
		}),
	}
	s.MembershipTx(ctx, nil, MembershipChange{Tenant: "unlisted"})
	placed, err := s.Place(ctx, "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	require.Len(t, seen, 1)
	c := seen[0]
	require.Equal(t, MembershipPlaced, c.Kind)
	require.Equal(t, "one", c.Tenant)
	require.Equal(t, p.ID, c.Project)
	require.Equal(t, p.ProductionID, c.Environment)
	require.Equal(t, placed.ComponentID, c.Component)
	require.Equal(t, "sandbox", c.ResourceKind)
	require.Equal(t, "main", c.ResourceID)
	require.NotEmpty(t, c.PlacementID)
	require.Equal(t, []MachineRef{{ID: "main", Incarnation: "inc-main", Position: 0}}, c.Machines)
	out, err := s.Remove(ctx, "one", p.ID, p.ProductionID, placed.ComponentID, Removal{Revision: placed.Revision})
	require.NoError(t, err)
	require.Len(t, seen, 2)
	c.Kind = MembershipRemoved
	c.Machines = nil
	require.Equal(t, c, seen[1])
	require.NoError(t, s.Delete(ctx, "one", p.ID, Removal{Revision: out.Revision}))
	require.Len(t, seen, 3)
	require.Equal(t, MembershipChange{Tenant: "one", Project: p.ID, Kind: MembershipProjectDeleted}, seen[2])
	var kinds []string
	require.NoError(t, s.DB.Select(&kinds, "SELECT kind FROM hook_probes ORDER BY kind"))
	require.Equal(t, []string{"placed", "project_deleted", "removed"}, kinds)

	tx, err := s.DB.BeginTxx(ctx, nil)
	require.NoError(t, err)
	defer tx.Rollback()
	s.MembershipTx(ctx, tx, MembershipChange{Tenant: "one", Kind: MembershipMoved})
	require.NoError(t, tx.Rollback())
	var count int
	require.NoError(t, s.DB.Get(&count, "SELECT count(*) FROM hook_probes"))
	require.Equal(t, 3, count, "a rolled back writer cannot leave a committed usage change")
}

type tenantHook struct {
	tenant string
	calls  int
}

func (h *tenantHook) ObservesTenant(tenant string) bool { return tenant == h.tenant }
func (h *tenantHook) ChangeTx(context.Context, *sqlx.Tx, time.Time, MembershipChange) error {
	h.calls++
	return nil
}

// A hook that records only some Hosting tenants must leave every other
// tenant's writer exactly as it is without hooks: no savepoint, timestamp
// or placement lookup. A nil transaction panics on the first statement.
func TestMembershipHooksSkipUnobservedTenantsBeforeSQL(t *testing.T) {
	hook := &tenantHook{tenant: "one"}
	s := &Store{Instances: Instances{"one": {}, "two": {}}, Membership: []MembershipHook{hook}}
	ctx := t.Context()
	require.NotPanics(t, func() {
		s.MembershipTx(ctx, nil, MembershipChange{Tenant: "two", Kind: MembershipProjectDeleted, Project: "p"})
		s.placementMembershipTx(ctx, nil, MembershipChange{Tenant: "two", Kind: MembershipPlaced, Project: "p", Environment: "e", Component: "c"}, "")
		s.AppMembershipTx(ctx, nil, "two", "label", MembershipPromoted)
		s.AppMembershipTx(ctx, nil, "two", "label", MembershipUnpublished)
	})
	require.Zero(t, hook.calls)
	require.True(t, Observes(hook, "one"))
	require.False(t, Observes(hook, "two"))
	require.True(t, Observes(membershipHookFunc(nil), "two"), "hooks without a filter see every Hosting tenant")
	// The listed tenant still reaches the hook through a real savepoint.
	require.Panics(t, func() { s.MembershipTx(ctx, nil, MembershipChange{Tenant: "one"}) })
}

func TestPGMembershipHookFilterKeepsListedTenant(t *testing.T) {
	s, p, in := groupingFixture(t)
	listed, other := &tenantHook{tenant: "one"}, &tenantHook{tenant: "two"}
	s.Membership = []MembershipHook{other, listed}
	placed, err := s.Place(t.Context(), "one", p.ID, p.ProductionID, in)
	require.NoError(t, err)
	_, err = s.Remove(t.Context(), "one", p.ID, p.ProductionID, placed.ComponentID, Removal{Revision: placed.Revision})
	require.NoError(t, err)
	require.Equal(t, 2, listed.calls)
	require.Zero(t, other.calls)
}
