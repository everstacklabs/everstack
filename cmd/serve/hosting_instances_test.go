package serve

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHostingRolloutStartup(t *testing.T) {
	t.Setenv("EVS_HOSTING_PROJECTS_ENABLED", "false")
	t.Setenv("EVS_HOSTING_PROJECTS_INSTANCES", "one")
	ids, err := hostingInstancesFromEnv()
	require.NoError(t, err)
	require.Empty(t, ids)
	t.Setenv("EVS_HOSTING_PROJECTS_ENABLED", "true")
	t.Setenv("EVS_HOSTING_PROJECTS_INSTANCES", ", ,")
	_, err = startAPI(t.Context(), nil, "", nil, nil, nil)
	require.ErrorContains(t, err, "EVS_HOSTING_PROJECTS_INSTANCES")
	err = startSSHProxyOnly(t.Context(), nil, nil)
	require.ErrorContains(t, err, "EVS_HOSTING_PROJECTS_INSTANCES")
	t.Setenv("EVS_HOSTING_PROJECTS_INSTANCES", "two, one,one")
	ids, err = hostingInstancesFromEnv()
	require.NoError(t, err)
	require.Equal(t, []string{"one", "two"}, ids.IDs())
}
