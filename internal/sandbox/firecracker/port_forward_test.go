package firecracker

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestGuestWebSocketRejectsRedirects(t *testing.T) {
	for _, path := range []string{"/shell", "/forward"} {
		t.Run(path, func(t *testing.T) {
			redirected := make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path {
					redirected <- struct{}{}
					http.NotFound(w, r)
					return
				}
				if r.Header.Get("Authorization") != "Bearer vm-token" {
					t.Error("missing VM bearer")
				}
				// A redirect to the same host could still send the bearer to
				// a different handler if only the destination IP were pinned.
				http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
			}))
			defer srv.Close()

			_, _, err := dialGuestAgentWS(t.Context(), strings.TrimPrefix(srv.URL, "http://"), path, "", "vm-token")
			if err == nil || !strings.Contains(err.Error(), "guest agent redirects are forbidden") {
				t.Fatalf("redirect error = %v", err)
			}
			select {
			case <-redirected:
				t.Fatal("followed a guest redirect")
			default:
			}
		})
	}
}

func TestOpenGuestPortForwardHTTPStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
	}{
		{"old guest", http.StatusNotFound},
		{"guest without bearer", http.StatusUnauthorized},
		{"nothing listening", http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != "/forward?port=3000" {
					t.Errorf("request URI = %s", r.URL.RequestURI())
				}
				w.WriteHeader(tc.code)
			}))
			defer srv.Close()
			_, err := openPortForwardWS(t.Context(), strings.TrimPrefix(srv.URL, "http://"), "vm-token", 3000)
			if (tc.code == http.StatusNotFound || tc.code == http.StatusUnauthorized) && !errors.Is(err, ErrPortForwardOldGuest) {
				t.Fatalf("%d returned %v", tc.code, err)
			}
			var notListening *sandbox.PortNotListeningError
			if tc.code == http.StatusBadGateway && (!errors.As(err, &notListening) || notListening.Port != 3000) {
				t.Fatalf("502 returned %v", err)
			}
		})
	}
}

func TestOpenGuestPortForwardNoGuestIP(t *testing.T) {
	b := &FirecrackerBackend{vms: map[string]*MicroVM{"deny-vm": {}}}
	conn, err := b.OpenPortForward(t.Context(), "deny-vm", 3000)
	if conn != nil || !errors.Is(err, ErrPortForwardNoGuestIP) {
		t.Fatalf("missing guest IP returned %v, %v", conn, err)
	}
}
