package capabilities

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

func TestOriginalCapabilitiesJSON(t *testing.T) {
	var r Registry
	r.Freeze()
	// Compare every possible decision against the exact pre-registry map.
	for mask := 0; mask < 32; mask++ {
		access := projects.Permissions{Read: mask&1 != 0, Write: mask&2 != 0, Production: mask&4 != 0, Delete: mask&8 != 0}
		store := mask&16 != 0
		enabled := store && access.Read
		want, err := json.Marshal(map[string]bool{"enabled": enabled, "hosting_redesign": enabled, "can_write": enabled && access.Write,
			"can_place": enabled && access.Production, "can_change_production": enabled && access.Production,
			"can_delete": enabled && access.Delete})
		require.NoError(t, err)
		got, err := json.Marshal(r.Compute(t.Context(), Input{Tenant: "one", Enabled: store, Access: access}))
		require.NoError(t, err)
		require.Equal(t, string(want), string(got), "mask %d", mask)
	}
}

func TestProviderIsolationAndRollout(t *testing.T) {
	var r Registry
	calls := 0
	keys := []string{"visible", "omitted"}
	r.Provide("one", keys, func(ctx context.Context, in Input) (map[string]bool, error) {
		calls++
		require.Equal(t, "listed", in.Tenant)
		require.Equal(t, t.Context(), ctx)
		return map[string]bool{"visible": true, "other": true, "undeclared": true, "can_delete": true}, nil
	})
	keys[0] = "can_delete"
	r.Provide("two", []string{"other"}, func(context.Context, Input) (map[string]bool, error) {
		return map[string]bool{"other": true, "visible": false}, errors.New("unavailable")
	})
	r.Freeze()

	in := Input{Tenant: "outside", Access: projects.Permissions{Read: true}}
	require.Equal(t, base(in), r.Compute(t.Context(), in))
	in = Input{Tenant: "listed", Enabled: true}
	denied := r.Compute(t.Context(), in)
	require.Contains(t, denied, "visible")
	require.False(t, denied["visible"])
	require.Zero(t, calls)

	in.Access.Read = true
	got := r.Compute(t.Context(), in)
	want := base(in)
	want["visible"], want["omitted"], want["other"] = true, false, false
	require.Equal(t, want, got)
	require.Equal(t, 1, calls)
}

func TestDependencies(t *testing.T) {
	var r Registry
	r.Requires("child", "parent")
	r.Requires("child", "can_write")
	r.Requires("parent", "source")
	r.Requires("orphan", "missing")
	r.Requires("cycle_a", "cycle_b")
	r.Requires("cycle_b", "cycle_a")
	r.Provide("one", []string{"child", "parent", "orphan", "cycle_a", "cycle_b"}, func(context.Context, Input) (map[string]bool, error) {
		return map[string]bool{"child": true, "parent": true, "orphan": true, "cycle_a": true, "cycle_b": true}, nil
	})
	r.Provide("two", []string{"source"}, func(_ context.Context, in Input) (map[string]bool, error) {
		return map[string]bool{"source": in.Tenant == "one"}, nil
	})
	r.Freeze()
	for _, tenant := range []string{"one", "two"} {
		for _, write := range []bool{false, true} {
			got := r.Compute(t.Context(), Input{Tenant: tenant, Enabled: true, Access: projects.Permissions{Read: true, Write: write}})
			require.Equal(t, tenant == "one", got["parent"])
			require.Equal(t, tenant == "one" && write, got["child"])
			require.False(t, got["orphan"])
			require.NotContains(t, got, "missing")
			require.False(t, got["cycle_a"])
			require.False(t, got["cycle_b"])
		}
	}
}

func TestRegistrationGuards(t *testing.T) {
	var r Registry
	p := func(context.Context, Input) (map[string]bool, error) { return nil, nil }
	r.Provide("first", []string{"feature", "can_read_feature"}, p)
	for _, key := range []string{"", "oneTwo", "one-two", "one__two", "3d", "can_read", "feature", "enabled", "can_delete"} {
		require.Panics(t, func() { r.Provide("second", []string{key}, p) }, key)
	}
	require.Panics(t, func() { r.Requires("can_write", "feature") })
	require.Panics(t, func() { r.Provide("second", []string{"twice", "twice"}, p) })
	r.Freeze()
	require.Panics(t, func() { r.Provide("late", []string{"late"}, p) })
	require.Panics(t, func() { r.Requires("feature", "late") })
}

func TestScopedProviderLeavesOtherInstancesUnchanged(t *testing.T) {
	var plain, scoped Registry
	plain.Freeze()
	calls := 0
	scoped.ProvideFor("pilot", []string{"pilot"}, projects.Instances{"one": {}}, func(_ context.Context, in Input) (map[string]bool, error) {
		calls++
		require.Equal(t, "one", in.Tenant)
		return map[string]bool{"pilot": true}, nil
	})
	scoped.Freeze()
	read := projects.Permissions{Read: true}
	for _, tenant := range []string{"two", "", "ONE"} {
		in := Input{Tenant: tenant, Enabled: true, Access: read}
		require.Equal(t, plain.Compute(t.Context(), in), scoped.Compute(t.Context(), in), tenant)
	}
	require.Zero(t, calls)
	got := scoped.Compute(t.Context(), Input{Tenant: "one", Enabled: true, Access: read})
	require.True(t, got["pilot"])
	require.Equal(t, 1, calls)
	require.Panics(t, func() { new(Registry).ProvideFor("pilot", []string{"pilot"}, nil, func(context.Context, Input) (map[string]bool, error) { return nil, nil }) })
}
