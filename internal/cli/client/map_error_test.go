package client

import (
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
)

func TestMapErrorUnauthenticatedNamesTheRightNextStep(t *testing.T) {
	cases := []struct {
		name, server, want, notWant string
	}{
		{"login token on a call it does not cover", "Invalid authorization token; use x-evs-api-key", "needs an API key", "run `evs login` first"},
		{"expired login", "invalid or expired CLI access token", "run `evs login` again", "API key"},
		{"bad api key", "Invalid API key", "API key was not accepted", ""},
		{"no credential at all", "", "run `evs login` first", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MapError(connect.NewError(connect.CodeUnauthenticated, errors.New(tc.server))).Error()
			if !strings.Contains(got, tc.want) {
				t.Fatalf("want %q in %q", tc.want, got)
			}
			if tc.notWant != "" && strings.Contains(got, tc.notWant) {
				t.Fatalf("did not want %q in %q", tc.notWant, got)
			}
		})
	}
}

func TestMapErrorPermissionDeniedKeepsTheServerReason(t *testing.T) {
	got := MapError(connect.NewError(connect.CodePermissionDenied, errors.New("this action needs an organization owner or admin"))).Error()
	if !strings.Contains(got, "owner or admin") {
		t.Fatalf("server reason lost: %q", got)
	}
}
