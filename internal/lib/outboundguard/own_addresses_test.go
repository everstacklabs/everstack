package outboundguard

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
)

// nodeAddr is a public DNS address used only with stubbed dials. A globally
// routable fixture exercises own-address denial rather than reserved-range denial.
const nodeAddr = "8.8.4.4"

func withOwnAddresses(t *testing.T, raw string) {
	t.Helper()
	prefixes, err := ParseOwnAddresses(raw)
	if err != nil {
		t.Fatalf("ParseOwnAddresses(%q): %v", raw, err)
	}
	t.Cleanup(SetOwnAddressesForTest(prefixes))
}

// countingDial records every connection the guard lets through and never
// touches the network.
func countingDial(dialed *atomic.Int32) DialFunc {
	return func(context.Context, string, string) (net.Conn, error) {
		dialed.Add(1)
		return nil, errors.New("test dialer: no network")
	}
}

func TestParseOwnAddresses(t *testing.T) {
	for raw, want := range map[string][]string{
		"":                           nil,
		"  ,, ":                      nil,
		"8.8.4.4":                    {"8.8.4.4/32"},
		"8.8.4.4/32, 2001:4860::/64": {"8.8.4.4/32", "2001:4860::/64"},
		"8.8.4.4 51.38.0.9/24":       {"8.8.4.4/32", "51.38.0.0/24"},
		"2001:4860:1:2::3":           {"2001:4860:1:2::3/128"},
		"::ffff:8.8.4.4":             {"8.8.4.4/32"},
	} {
		got, err := ParseOwnAddresses(raw)
		if err != nil {
			t.Errorf("ParseOwnAddresses(%q) error = %v", raw, err)
			continue
		}
		if len(got) != len(want) {
			t.Errorf("ParseOwnAddresses(%q) = %v, want %v", raw, got, want)
			continue
		}
		for i := range want {
			if got[i].String() != want[i] {
				t.Errorf("ParseOwnAddresses(%q)[%d] = %s, want %s", raw, i, got[i], want[i])
			}
		}
	}
	for _, raw := range []string{"not-an-ip", "8.8.4.4/33", "8.8.4", "node.example.com"} {
		if _, err := ParseOwnAddresses(raw); err == nil {
			t.Errorf("ParseOwnAddresses(%q) was accepted, want an error", raw)
		}
	}
}

// The ports are the ones a tenant's workflow HTTP nodes probed on the
// production node on 2026-11-29 (the gateway service port, the Kubernetes
// API, the kubelet, the sandbox agent, the SSH proxy, the NodePort range),
// plus 443 and 80: the ingress is refused too, because the staff console's IP
// allow-list trusts the pod network and the same tenant fetched it that way.
func TestOwnAddressIsRefusedOnEveryPort(t *testing.T) {
	withOwnAddresses(t, nodeAddr)

	var dialed atomic.Int32
	dial := guardedDialContext(Config{Dial: countingDial(&dialed)})

	for _, port := range []string{"443", "80", "8089", "8095", "6443", "10250", "9090", "9091", "2222", "5432", "29999", "30000", "32468", "0"} {
		_, err := dial(context.Background(), "tcp", net.JoinHostPort(nodeAddr, port))
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("dial %s:%s error = %v, want ErrBlocked", nodeAddr, port, err)
		}
	}
	if n := dialed.Load(); n != 0 {
		t.Fatalf("%d connection(s) were attempted to a platform address", n)
	}

	// Any other public address is untouched, on any port.
	if _, err := dial(context.Background(), "tcp", "8.8.8.8:8089"); errors.Is(err, ErrBlocked) {
		t.Errorf("dial 8.8.8.8:8089 was blocked: %v", err)
	}
	if n := dialed.Load(); n != 1 {
		t.Errorf("allowed dials = %d, want 1", n)
	}
}

// A hostname is no way around it: the check is on the resolved address, and
// one platform address among several refuses the whole request. The staff
// console and a tenant's own instance host both resolve to the node.
func TestHostnameResolvingToAnOwnAddressIsRefused(t *testing.T) {
	withOwnAddresses(t, nodeAddr+"/32")

	var dialed atomic.Int32
	for _, resolved := range [][]netip.Addr{
		{netip.MustParseAddr(nodeAddr)},
		{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr(nodeAddr)},
		{netip.MustParseAddr("::ffff:" + nodeAddr)},
	} {
		dial := guardedDialContext(Config{Resolver: staticResolver(resolved...), Dial: countingDial(&dialed)})
		for _, address := range []string{
			"rebind.attacker.example:10250",
			"operations-dev.ops.eu-gra-1.everstack.ai:443",
			"acme-a1b2c3.eu-gra-1.everstack.ai:443",
		} {
			if _, err := dial(context.Background(), "tcp", address); !errors.Is(err, ErrBlocked) {
				t.Errorf("%s resolved to %v: error = %v, want ErrBlocked", address, resolved, err)
			}
		}
	}
	if n := dialed.Load(); n != 0 {
		t.Fatalf("%d connection(s) were attempted", n)
	}
}

// The connect-time hook is the last line: it must refuse the same targets
// even if a caller reached the dialer some other way.
func TestControlCheckRefusesOwnAddresses(t *testing.T) {
	withOwnAddresses(t, nodeAddr)

	for _, address := range []string{nodeAddr + ":443", nodeAddr + ":6443", nodeAddr + ":10250", "[::ffff:" + nodeAddr + "]:8089"} {
		if err := controlCheck("tcp", address, nil); !errors.Is(err, ErrBlocked) {
			t.Errorf("controlCheck(%s) = %v, want ErrBlocked", address, err)
		}
	}
	if err := controlCheck("tcp", "8.8.8.8:443", nil); err != nil {
		t.Errorf("controlCheck(8.8.8.8:443) = %v, want allowed", err)
	}
}

func TestNoOwnAddressesChangesNothing(t *testing.T) {
	withOwnAddresses(t, "")

	var dialed atomic.Int32
	dial := guardedDialContext(Config{Dial: countingDial(&dialed)})
	if _, err := dial(context.Background(), "tcp", nodeAddr+":8089"); errors.Is(err, ErrBlocked) {
		t.Errorf("with no own addresses configured the dial was blocked: %v", err)
	}
}
