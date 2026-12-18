//go:build !enterprise && !dev && !internal

package v1

import (
	"encoding/json"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/usage"
	"github.com/stretchr/testify/require"
)

// Physical usage stays available without a hosted price book, including for
// pre-existing rows that have monetary data. Pagination is tenant scoped.
func TestCommunityHostingUsageIsolationAndPaging(t *testing.T) {
	f := newUsageHTTP(t)
	f.seed(t, usageOne, f.own, "web", 31)
	f.seed(t, usageTwo, f.other, "foreign", 1)
	member := usageUser(t, usageOne, usageOrg, "member")
	other := usageUser(t, usageTwo, usageOrg, "member")
	path := usageProjectPath(f.own.ID)
	getUsage(t, f, member, usageProjectPath(f.other.ID), 404)
	getUsage(t, f, other, path, 404)
	var first, second usage.Project
	read := func(url string, into *usage.Project) {
		t.Helper()
		raw := getUsage(t, f, member, url, 200)
		require.NotContains(t, raw, "compute.sandbox_charge")
		require.NotContains(t, raw, "foreign")
		require.NotContains(t, raw, "DO_NOT_SEND")
		require.NoError(t, json.Unmarshal([]byte(raw), into))
		require.Nil(t, into.Pricing)
		require.Nil(t, into.Totals.SandboxChargeMicros)
		require.Nil(t, into.Totals.EstimateMicros)
		require.NotEmpty(t, into.Rows)
		for _, row := range into.Rows {
			require.Nil(t, row.EstimateMicros)
		}
	}
	read(path, &first)
	require.NotNil(t, first.Next)
	read(path+"?after="+*first.Next, &second)
	require.Nil(t, second.Next)
	require.Equal(t, first.Revision, second.Revision)
	getUsage(t, f, other, usageProjectPath(f.other.ID)+"?after="+*first.Next, 400)
}
