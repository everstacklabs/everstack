package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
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

func TestRefuseCrossHostRedirect(t *testing.T) {
	mk := func(raw string) *http.Request {
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	first := mk("https://api.example.test/everstack.agents.v1.AgentsService/ListAgents")
	if err := refuseCrossHostRedirect(mk("https://api.example.test/other"), []*http.Request{first}); err != nil {
		t.Fatalf("same host redirect should be followed, got %v", err)
	}
	for _, target := range []string{"https://evil.example.test/steal", "https://api.example.test.evil.test/x", "http://api.example.test:8080/x"} {
		if err := refuseCrossHostRedirect(mk(target), []*http.Request{first}); err == nil {
			t.Errorf("redirect to %s must be refused", target)
		}
	}
}

// End to end: a server that redirects to another host must not cause the
// API key to be sent there.
func TestCredentialsDoNotFollowRedirectsToAnotherHost(t *testing.T) {
	var leaked string
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("x-evs-api-key") + r.Header.Get("Authorization")
	}))
	defer other.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer api.Close()

	f := New(Options{APIURL: api.URL, APIKey: "sk-test-secret"})
	resp, err := f.HTTPClient().Get(api.URL + "/anything")
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected the cross-host redirect to be refused")
	}
	if leaked != "" {
		t.Fatal("the credential reached the redirect target")
	}
}
