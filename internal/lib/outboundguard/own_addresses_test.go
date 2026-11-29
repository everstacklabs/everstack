package outboundguard

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
)

// nodeAddr stands in for the public address of the node the gateway runs on.
const nodeAddr = "192.0.2.10"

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
		"":                                nil,
		"  ,, ":                           nil,
		"192.0.2.10":                    {"192.0.2.10/32"},
		"192.0.2.10/32, 2001:41d0::/64": {"192.0.2.10/32", "2001:41d0::/64"},
		"192.0.2.10 51.38.0.9/24":       {"192.0.2.10/32", "51.38.0.0/24"},
		"2001:41d0:1:2::3":                {"2001:41d0:1:2::3/128"},
		"::ffff:192.0.2.10":             {"192.0.2.10/32"},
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
	for _, raw := range []string{"not-an-ip", "192.0.2.10/33", "37.59.98", "node.example.com"} {
		if _, err := ParseOwnAddresses(raw); err == nil {
			t.Errorf("ParseOwnAddresses(%q) was accepted, want an error", raw)
		}
	}
}

// The ports are the ones a tenant's workflow HTTP nodes probed on the
func TestOwnAddressIsReachableOnPort443Only(t *testing.T) {
	withOwnAddresses(t, nodeAddr)

	var dialed atomic.Int32
	dial := guardedDialContext(Config{Dial: countingDial(&dialed)})

	for _, port := range []string{"8089", "8095", "6443", "10250", "9090", "9091", "2222", "80", "29999", "30000", "32468", "0", "4430"} {
		_, err := dial(context.Background(), "tcp", net.JoinHostPort(nodeAddr, port))
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("dial %s:%s error = %v, want ErrBlocked", nodeAddr, port, err)
		}
	}
	if n := dialed.Load(); n != 0 {
		t.Fatalf("%d connection(s) were attempted to refused ports on a platform address", n)
	}

	// 443 is the public ingress an outside caller can already reach.
	if _, err := dial(context.Background(), "tcp", net.JoinHostPort(nodeAddr, "443")); errors.Is(err, ErrBlocked) {
		t.Errorf("dial %s:443 was blocked: %v", nodeAddr, err)
	}
	// Any other public address is untouched, on any port.
	if _, err := dial(context.Background(), "tcp", "8.8.8.8:8089"); errors.Is(err, ErrBlocked) {
		t.Errorf("dial 8.8.8.8:8089 was blocked: %v", err)
	}
	if n := dialed.Load(); n != 2 {
		t.Errorf("allowed dials = %d, want 2", n)
	}
}

// A hostname is no way around it: the check is on the resolved address, and
// one platform address among several refuses the whole request.
func TestHostnameResolvingToAnOwnAddressIsRefused(t *testing.T) {
	withOwnAddresses(t, nodeAddr+"/32")

	var dialed atomic.Int32
	for _, resolved := range [][]netip.Addr{
		{netip.MustParseAddr(nodeAddr)},
		{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr(nodeAddr)},
		{netip.MustParseAddr("::ffff:" + nodeAddr)},
	} {
		dial := guardedDialContext(Config{Resolver: staticResolver(resolved...), Dial: countingDial(&dialed)})
		_, err := dial(context.Background(), "tcp", "rebind.attacker.example:10250")
		if !errors.Is(err, ErrBlocked) {
			t.Errorf("resolved %v: error = %v, want ErrBlocked", resolved, err)
		}
	}
	if n := dialed.Load(); n != 0 {
		t.Fatalf("%d connection(s) were attempted", n)
	}

	// The tenant's own instance URL (same address, port 443) still works.
	dial := guardedDialContext(Config{Resolver: staticResolver(netip.MustParseAddr(nodeAddr)), Dial: countingDial(&dialed)})
	if _, err := dial(context.Background(), "tcp", "acme-a1b2c3.eu-gra-1.everstack.ai:443"); errors.Is(err, ErrBlocked) {
		t.Errorf("own instance URL on 443 was blocked: %v", err)
	}
}

// The connect-time hook is the last line: it must refuse the same targets
// even if a caller reached the dialer some other way.
func TestControlCheckRefusesOwnAddressPorts(t *testing.T) {
	withOwnAddresses(t, nodeAddr)

	for _, address := range []string{nodeAddr + ":6443", nodeAddr + ":10250", "[::ffff:" + nodeAddr + "]:8089"} {
		if err := controlCheck("tcp", address, nil); !errors.Is(err, ErrBlocked) {
			t.Errorf("controlCheck(%s) = %v, want ErrBlocked", address, err)
		}
	}
	if err := controlCheck("tcp", nodeAddr+":443", nil); err != nil {
		t.Errorf("controlCheck(%s:443) = %v, want allowed", nodeAddr, err)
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
