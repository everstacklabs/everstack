package cloudinstances

import (
	"context"
	"strings"
	"testing"

	controlplanev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1"
)

// The organization token is sent to the instance gateway, so a plain HTTP
// gateway URL is refused unless it is a local development address.
func TestWhoamiRefusesPlainHTTPGatewayBeforeSendingToken(t *testing.T) {
	catalog := &Catalog{cloudURL: "https://app.everstack.test", token: "header.payload.signature"}
	for _, gatewayURL := range []string{"http://tenant.everstack.test", "ftp://tenant.everstack.test", "https://user@tenant.everstack.test"} {
		_, err := catalog.Whoami(context.Background(), &controlplanev1.GatewayInstance{Slug: "tenant", GatewayUrl: gatewayURL})
		if err == nil || !strings.Contains(err.Error(), "invalid gateway URL") {
			t.Fatalf("%s: err = %v, want invalid gateway URL", gatewayURL, err)
		}
	}
}

func TestIsLoopback(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "::1": true,
		"tenant.everstack.test": false, "10.0.0.1": false, "localhost.evil.test": false,
	} {
		if got := isLoopback(host); got != want {
			t.Errorf("isLoopback(%q) = %v, want %v", host, got, want)
		}
	}
}
