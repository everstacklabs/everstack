package firecracker

import (
	"reflect"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestGuestResolvers(t *testing.T) {
	cases := []struct {
		name string
		cfg  *NetworkConfig
		want []string
	}{
		{
			name: "nil cfg",
			cfg:  nil,
			want: nil,
		},
		{
			name: "whitelist mode returns host TAP IP",
			cfg: &NetworkConfig{
				Mode:       sandbox.NetworkWhitelist,
				HostIP:     "10.0.42.1",
				DNSServers: []string{"8.8.8.8", "1.1.1.1"},
			},
			want: []string{"10.0.42.1"},
		},
		{
			name: "allow mode returns upstream resolvers",
			cfg: &NetworkConfig{
				Mode:       sandbox.NetworkAllow,
				HostIP:     "10.0.42.1",
				DNSServers: []string{"8.8.8.8", "1.1.1.1"},
			},
			want: []string{"8.8.8.8", "1.1.1.1"},
		},
		{
			name: "deny mode returns upstream resolvers (proxy not used)",
			cfg: &NetworkConfig{
				Mode:       sandbox.NetworkDeny,
				HostIP:     "10.0.42.1",
				DNSServers: []string{"8.8.8.8"},
			},
			want: []string{"8.8.8.8"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.cfg.GuestResolvers()
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestVMChainName(t *testing.T) {
	// iptables chain names are capped at 28 chars. TAP names are <=15 chars,
	// so "EVS-<tap>" must always fit.
	cases := []struct {
		tap  string
		want string
	}{
		{"tap-abc123", "EVS-tap-abc123"},
		{"tap-0123456789a", "EVS-tap-0123456789a"},
	}
	for _, tc := range cases {
		got := vmChainName(tc.tap)
		if got != tc.want {
			t.Fatalf("vmChainName(%q): got %q, want %q", tc.tap, got, tc.want)
		}
		if len(got) > 28 {
			t.Fatalf("chain name %q exceeds iptables 28-char limit", got)
		}
	}
}
