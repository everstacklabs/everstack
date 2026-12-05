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
	own, err := outboundguard.ParseOwnAddresses("8.8.4.4,2001:4860:4860::8888")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(outboundguard.SetOwnAddressesForTest(own))

	for _, address := range []string{"8.8.4.4:443", "8.8.4.4:8089", "[::ffff:8.8.4.4]:6443", "[2001:4860:4860::8888]:443"} {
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
	if err := ssrfSafeControl("tcp", "8.8.4.4:443", nil); err != nil {
		t.Errorf("with no own addresses configured the dial was refused: %v", err)
	}
}
