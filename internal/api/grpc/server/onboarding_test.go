package server

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestOnboardingClientForwardedByRESTGateway(t *testing.T) {
	req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
	req.Header.Set("x-everstack-client", "console")
	md := gatewayRequestMetadata(context.Background(), req)
	if got := md.Get("x-everstack-client"); len(got) != 1 || got[0] != "console" {
		t.Fatalf("console tag not forwarded: %v", got)
	}
}
