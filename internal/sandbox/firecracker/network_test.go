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

func TestNormalizeNetworkMode(t *testing.T) {
	cases := []struct {
		name string
		in   sandbox.NetworkMode
		want sandbox.NetworkMode
	}{
		{"empty defaults to allow", "", sandbox.NetworkAllow},
		{"allow", sandbox.NetworkAllow, sandbox.NetworkAllow},
		{"whitelist", sandbox.NetworkWhitelist, sandbox.NetworkWhitelist},
		{"deny", sandbox.NetworkDeny, sandbox.NetworkDeny},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeNetworkMode(tc.in)
			if err != nil {
				t.Fatalf("normalizeNetworkMode(%q) error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("normalizeNetworkMode(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	if _, err := normalizeNetworkMode("surprise"); err == nil {
		t.Fatal("normalizeNetworkMode(invalid) expected error")
	}
}

func TestTapNameForVM(t *testing.T) {
	// IFNAMSIZ caps interface names at 15 usable chars on Linux. The hash
	// scheme must fit and must not collide for two distinct vmIDs that
	// share a long prefix — that's exactly what bit the previous
	// left-truncation scheme.
	cases := []struct {
		name string
		vmID string
	}{
		{"persistent agent", "wks_b9788bd0-f7df-43af-a1ac-4ac25173717d"},
		{"manual sandbox a", "sbx_manual_cc68fc53-64ba-4801-9712-bf4b65e02867"},
		{"manual sandbox b", "sbx_manual_dd79ad64-75cb-5912-a823-cf5c76f13978"},
		{"trooper prefix", "trp-agent-xyz-9999999999"},
	}

	seen := map[string]string{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tapNameForVM(tc.vmID)
			if len(got) > 15 {
				t.Fatalf("tapNameForVM(%q) = %q (len=%d) exceeds IFNAMSIZ-1", tc.vmID, got, len(got))
			}
			if prev, ok := seen[got]; ok {
				t.Fatalf("collision: tapNameForVM(%q) = %q already taken by %q", tc.vmID, got, prev)
			}
			seen[got] = tc.vmID
		})
	}

	// Determinism: same vmID always maps to the same TAP name, otherwise
	// cleanup (which looks up the device by name) would orphan the rule.
	if tapNameForVM("foo") != tapNameForVM("foo") {
		t.Fatal("tapNameForVM must be deterministic")
	}
}

func TestReadHostNameserversParse(t *testing.T) {
	// Indirect: we can't easily inject /etc/resolv.conf. Verify the
	// parsing logic against synthetic input that mirrors what the
	// fcagent pod's resolv.conf typically looks like.
	cases := []struct {
		name    string
		content string
		want    []string
	}{
		{
			name: "k3s cluster default",
			content: `search default.svc.cluster.local svc.cluster.local cluster.local
nameserver 10.43.0.10
options ndots:5`,
			want: []string{"10.43.0.10"},
		},
		{
			name: "multiple resolvers",
			content: `nameserver 10.43.0.10
nameserver 1.1.1.1`,
			want: []string{"10.43.0.10", "1.1.1.1"},
		},
		{
			name: "ipv6 entries skipped",
			content: `nameserver 10.43.0.10
nameserver fd00::1
nameserver 1.1.1.1`,
			want: []string{"10.43.0.10", "1.1.1.1"},
		},
		{
			name:    "empty",
			content: "",
			want:    nil,
		},
		{
			name:    "comments and blank lines",
			content: "# host resolv\n\nnameserver  10.43.0.10\n",
			want:    []string{"10.43.0.10"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseResolverContent(tc.content)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestComputeVMMTU(t *testing.T) {
	// Empty iface name → fallback. Verifies the safety branch.
	if got := computeVMMTU(""); got != vmFallbackMTU {
		t.Fatalf("empty iface should return fallback %d, got %d", vmFallbackMTU, got)
	}
	// Non-existent iface should also hit the fallback rather than panic.
	if got := computeVMMTU("no-such-iface-xyz"); got != vmFallbackMTU {
		t.Fatalf("missing iface should return fallback %d, got %d", vmFallbackMTU, got)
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
