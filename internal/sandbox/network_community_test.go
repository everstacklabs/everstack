package sandbox

import (
	"context"
	"slices"
	"testing"
)

func TestCommunityNetworkRetainsOperatorRestrictions(t *testing.T) {
	var m SandboxManager
	for _, mode := range []NetworkMode{NetworkDeny, NetworkWhitelist, NetworkAllow} {
		cfg := InstanceConfig{NetworkMode: mode, AllowedHosts: []string{"example.test"}, DNSServers: []string{"192.0.2.1"}}
		got, err := m.prepareCloudLaunch(t.Context(), cfg)
		if err != nil || got.NetworkMode != mode || !slices.Equal(got.AllowedHosts, []string{"example.test"}) || !slices.Equal(got.DNSServers, []string{"192.0.2.1"}) {
			t.Fatalf("unexpected change to operator network policy for %q: %v", mode, err)
		}
	}
	m.ConfigureCloudNetwork(func(context.Context, string) (bool, error) {
		t.Fatal("unexpected managed access lookup")
		return true, nil
	}, nil)
	if _, err := m.prepareCloudLaunch(t.Context(), InstanceConfig{NetworkMode: NetworkAllow}); err == nil {
		t.Fatal("accepted a managed callback without a managed network policy")
	}
}
