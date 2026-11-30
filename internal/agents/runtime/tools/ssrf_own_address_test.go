package tools

import (
	"net"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/outboundguard"
)

// web_fetch must refuse the platform's own public address like the tenant
// egress guard does: from inside, it reaches host ports and passes ingress
// allow-lists that trust the pod network.
func TestWebFetchGuardRefusesPlatformOwnAddress(t *testing.T) {
	own, err := outboundguard.ParseOwnAddresses("192.0.2.10,2001:41d0:305:2100::bb4b")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(outboundguard.SetOwnAddressesForTest(own))

	for _, address := range []string{"192.0.2.10:443", "192.0.2.10:8089", "[::ffff:192.0.2.10]:6443", "[2001:41d0:305:2100::bb4b]:443"} {
		if err := ssrfSafeControl("tcp", address, nil); err == nil {
			t.Errorf("ssrfSafeControl(%s) allowed a platform address", address)
		}
	}
	if isDeniedDialIP(net.ParseIP("8.8.8.8")) {
		t.Error("a public address was denied")
	}
}

func TestWebFetchGuardUnchangedWithoutOwnAddresses(t *testing.T) {
	t.Cleanup(outboundguard.SetOwnAddressesForTest(nil))
	if err := ssrfSafeControl("tcp", "192.0.2.10:443", nil); err != nil {
		t.Errorf("with no own addresses configured the dial was refused: %v", err)
	}
}
