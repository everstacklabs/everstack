package projects

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace/noop"
)

func TestHostingInstanceList(t *testing.T) {
	for _, raw := range []string{"", ", ,", "*", "instance-*", "two words"} {
		_, err := ParseInstances(raw)
		require.ErrorContains(t, err, "EVS_HOSTING_PROJECTS_INSTANCES")
	}
	ids, err := ParseInstances(" one ,Two,one")
	require.NoError(t, err)
	require.Equal(t, []string{"Two", "one"}, ids.IDs())
	s := &Store{Instances: ids}
	require.Same(t, s, s.For("one"))
	require.Same(t, s, s.For("Two"))
	for _, id := range []string{"", "two", "one-more", " one", "one,Two"} {
		require.Nil(t, s.For(id))
	}
	require.Nil(t, (&Store{}).For("one"))
	require.Nil(t, (*Store)(nil).For("one"))
}

// Call every exported hook without a database or transaction. Rendering a
// disabled instance must neither query hosting state nor change legacy writes.
func TestHostingUnlistedStore(t *testing.T) {
	s := &Store{Instances: Instances{"listed": {}}, IssueTracer: noop.NewTracerProvider().Tracer("test")}
	ctx := t.Context()
	const other = "not-listed"
	ids := []string{"machine"}
	r := reflect.TypeOf(s)
	checked := map[string]bool{}
	check := func(name string, run func() error, want error) {
		t.Helper()
		checked[name] = true
		t.Run(name, func(t *testing.T) { require.ErrorIs(t, run(), want) })
	}
	check("Create", func() error { _, e := s.Create(ctx, other, "user", "slug", "Name"); return e }, ErrNotFound)
	check("List", func() error { _, e := s.List(ctx, other, ""); return e }, ErrNotFound)
	check("DirectoryWithBuckets", func() error { _, e := s.DirectoryWithBuckets(ctx, other, "", "cell"); return e }, ErrNotFound)
	check("EnvironmentWithBuckets", func() error { _, e := s.EnvironmentWithBuckets(ctx, other, "shop", "production", "cell"); return e }, ErrNotFound)
	check("Directory", func() error { _, e := s.Directory(ctx, other, ""); return e }, ErrNotFound)
	check("DirectoryWithProducts", func() error { _, e := s.DirectoryWithProducts(ctx, other, "", "cell", ProductAccess{}); return e }, ErrNotFound)
	check("EnvironmentWithProducts", func() error {
		_, e := s.EnvironmentWithProducts(ctx, other, "shop", "production", "cell", ProductAccess{})
		return e
	}, ErrNotFound)
	check("UnplacedWithProducts", func() error { _, e := s.UnplacedWithProducts(ctx, other, "", ProductAccess{}); return e }, ErrNotFound)
	check("Rename", func() error { _, e := s.Rename(ctx, other, "id", 1, "new", "New"); return e }, ErrNotFound)
	check("Delete", func() error { return s.Delete(ctx, other, "id", Removal{Revision: 1}) }, ErrNotFound)
	check("Place", func() error {
		_, e := s.Place(ctx, other, "id", "env", Placement{Revision: 1, Name: "Site", SandboxID: "machine", Slug: "site"})
		return e
	}, ErrNotFound)
	check("Remove", func() error { _, e := s.Remove(ctx, other, "id", "env", "comp", Removal{Revision: 1}); return e }, ErrNotFound)
	check("CreateTx", func() error { _, e := s.CreateTx(ctx, nil, other, "user", "slug", "Name"); return e }, ErrNotFound)
	check("EditTx", func() error { _, e := s.EditTx(ctx, nil, other, "id", 1); return e }, ErrNotFound)
	check("PlaceTx", func() error {
		_, e := s.PlaceTx(ctx, nil, other, nil, "env", Placement{Name: "Site", SandboxID: "machine", Slug: "site"})
		return e
	}, ErrNotFound)
	check("RemoveTx", func() error { return s.RemoveTx(ctx, nil, other, nil, "env", "comp", Removal{}) }, ErrNotFound)
	check("Unplaced", func() error { _, e := s.Unplaced(ctx, other, ""); return e }, ErrNotFound)
	check("ScopeActivity", func() error {
		_, e := s.ScopeActivity(ctx, other, ActivityScope{Project: "id"}, ProductAccess{}, "cell")
		return e
	}, ErrNotFound)
	check("Environment", func() error { _, e := s.Environment(ctx, other, "shop", "production"); return e }, ErrNotFound)
	check("CheckBucketView", func() error { return s.CheckBucketView(ctx, other, "cell") }, ErrNotFound)
	check("DeploymentThings", func() error { _, e := s.DeploymentThings(ctx, other, "cell", ProductAccess{}); return e }, ErrNotFound)
	for _, f := range []ThingFacts{FactsCards, FactsRules, FactsCount} {
		check("DeploymentThingsFor", func() error { _, e := s.DeploymentThingsFor(ctx, other, "cell", ProductAccess{}, f); return e }, ErrNotFound)
	}
	check("DeploymentThingsBy", func() error {
		_, e := s.DeploymentThingsBy(ctx, other, "cell", ProductAccess{}, FactsCount, ThingID, ids)
		return e
	}, ErrNotFound)
	check("DeploymentEvents", func() error {
		_, e := s.DeploymentEvents(ctx, other, time.Now(), "cell", ProductAccess{})
		return e
	}, ErrNotFound)
	checked["ActorNames"] = true
	require.Nil(t, s.ActorNames(ctx, other, ids))
	check("CheckMachines", func() error { return s.CheckMachines(ctx, other, ids, true) }, nil)
	check("CheckMachinesTx", func() error { return s.CheckMachinesTx(ctx, nil, other, ids, true) }, nil)
	check("CheckRecovery", func() error { return s.CheckRecovery(ctx, other, "id") }, nil)
	check("CheckSession", func() error { return s.CheckSession(ctx, other, "session", ids, true) }, nil)
	check("CheckWorkload", func() error { return s.CheckWorkload(ctx, other, ids, ids, "") }, nil)
	check("CheckWrite", func() error { return s.CheckWrite(ctx, nil, other, "id", &Publish{Port: 6080}, true) }, nil)
	// Push-only entry points must refuse the job before using even a supplied
	// transaction. A legacy caller still has the unchanged behavior above.
	check("LockPushPool", func() error { return s.LockPushPool(ctx, &sqlx.Tx{}, other, ids) }, ErrForbidden)
	check("CheckPushWrite", func() error {
		return s.CheckPushWrite(ctx, &sqlx.Tx{}, other, "id", "placement", &Publish{Port: 3000}, nil)
	}, ErrForbidden)
	check("CheckPushDatabaseTx", func() error {
		return s.CheckPushDatabaseTx(ctx, &sqlx.Tx{}, other, "app", "version", "db", nil)
	}, ErrForbidden)
	check("CheckAgent", func() error { return s.CheckAgent(ctx, other, "20000000-0000-0000-0000-000000000001", true) }, nil)
	check("CheckDatabase", func() error { return s.CheckDatabase(ctx, other, "db") }, nil)
	check("CheckDatabaseTx", func() error { return s.CheckDatabaseTx(ctx, nil, other, "db") }, nil)
	check("CheckRetirement", func() error { return s.CheckRetirement(ctx, nil, other, "db") }, nil)
	check("CheckSSHKeyDelete", func() error { return s.CheckSSHKeyDelete(ctx, other, 1, "user") }, nil)
	check("CheckCheckpoint", func() error { return s.CheckCheckpoint(ctx, other, "checkpoint", true) }, nil)
	check("CheckCron", func() error { return s.CheckCron(ctx, other, 1, true) }, nil)
	check("CheckWebhook", func() error { return s.CheckWebhook(ctx, other, 1) }, nil)
	check("CheckCoding", func() error { return s.CheckCoding(ctx, other, "p", "task", "request") }, nil)
	check("CheckVolumeMounts", func() error { return s.CheckVolumeMounts(ctx, nil, other, "machine", ids) }, nil)
	check("LockVolumeDelete", func() error {
		unlock, e := s.LockVolumeDelete(ctx, other, "disk")
		if e == nil {
			unlock()
		}
		return e
	}, nil)
	check("ReleaseServed", func() error { return s.ReleaseServed(ctx, nil, other, "app", "rel", "user") }, nil)
	check("VariablesChanged", func() error { return s.VariablesChanged(ctx, nil, other, "app", []VariableChange{{Name: "HOST"}}) }, nil)
	sentinel := errors.New("legacy write")
	db := &sqlx.DB{}
	checked["WriteAutomation"] = true
	t.Run("WriteAutomation", func(t *testing.T) {
		writes := 0
		err := s.WriteAutomation(ctx, db, other, AutomationTarget{}, func(got sqlx.ExtContext) error {
			require.Same(t, db, got)
			writes++
			return sentinel
		})
		require.ErrorIs(t, err, sentinel)
		require.Equal(t, 1, writes)
	})
	s.Membership = []MembershipHook{membershipHookFunc(func(context.Context, *sqlx.Tx, time.Time, MembershipChange) error {
		t.Fatal("unlisted instance ran a membership hook")
		return nil
	})}
	s.MembershipTx(ctx, nil, MembershipChange{Tenant: other, Kind: MembershipPlaced})
	s.AppMembershipTx(ctx, nil, other, "app", MembershipPromoted)
	require.False(t, s.CanWriteEnvironment(ctx, other, "production"))
	require.False(t, s.EnabledFor(other))
	require.Nil(t, s.For(other))
	require.Empty(t, s.TrafficPlacement(ctx, other, "machine", "inc", time.Now()))
	s.ReleaseFailed(ctx, other, "app", "rel", time.Now())
	s.HealthFailed(ctx, other, "app", "rel", time.Now())
	rec := s.NewRequestRecorder()
	rec.RecordRequest(other, "placement", time.Now(), time.Second, 500)
	rec.Stop()
	for i := 0; i < r.NumMethod(); i++ {
		name := r.Method(i).Name
		switch name {
		case "EnabledFor", "For", "ReleaseFailed", "HealthFailed", "NewRequestRecorder", "TrafficPlacement",
			"CanWriteEnvironment", "MembershipTx", "AppMembershipTx":
			continue
		}
		require.True(t, checked[name], "cover %s with no DB", name)
	}
	require.ErrorIs(t, s.CheckMachines(ctx, "listed", ids, true), errAccessUnavailable)
}
