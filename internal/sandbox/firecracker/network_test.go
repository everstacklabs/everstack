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
