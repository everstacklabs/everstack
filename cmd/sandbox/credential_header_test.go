package sandbox

import (
	"net/http"
	"testing"
)

func TestSetCredentialHeader(t *testing.T) {
	cases := []struct {
		name, credential, wantAuth, wantKey string
	}{
		{"api key goes in the api key header", "sk-mf-abc123", "", "sk-mf-abc123"},
		{"a key that merely starts like a token is still a key", "eyJnotatoken", "", "eyJnotatoken"},
		{"nothing set for an empty credential", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodGet, "http://example.invalid/v1/sandbox/x/logs/stream", nil)
			setCredentialHeader(req, tc.credential)
			if got := req.Header.Get("Authorization"); got != tc.wantAuth {
				t.Errorf("Authorization = %q, want %q", got, tc.wantAuth)
			}
			if got := req.Header.Get("x-evs-api-key"); got != tc.wantKey {
				t.Errorf("x-evs-api-key = %q, want %q", got, tc.wantKey)
			}
		})
	}
}
