package serve

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/cli/oauthflow"
	"github.com/gorilla/mux"
)

func TestManagedCLIAuthUsesCloudIssuerBeforeBuiltinRoutes(t *testing.T) {
	paths := []string{
		"/oauth/authorize", "/oauth/token", "/oauth/revoke",
		"/everstack.auth.v1.AuthService/CreateDeviceAuthorization",
		"/everstack.auth.v1.AuthService/ExchangeDeviceCode",
		"/everstack.auth.v1.AuthService/ApproveDeviceAuthorization",
		"/everstack.auth.v1.AuthService/GetDeviceAuthorizationStatus",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			cloudCalls := 0
			cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				cloudCalls++
				if r.Header.Get("X-Forwarded-Host") != "tenant.example.test" || r.Header.Get("X-Forwarded-Proto") != "https" {
					t.Errorf("cloud issuer received caller-controlled instance origin")
				}
				if r.Header.Get("Forwarded") != "" {
					t.Error("caller Forwarded header reached issuer")
				}
				if r.Header.Get(deviceauth.ManagedInstanceHostHeader) != "tenant.example.test" {
					t.Error("managed device exchange lost its instance selector")
				}
				if r.URL.Path != path || r.URL.RawQuery != "state=test-state" {
					t.Error("authorization path or state changed")
				}
				body, _ := io.ReadAll(r.Body)
				if string(body) != "test-request" || r.Header.Get("Cookie") != "session=test-cookie" {
					t.Error("authorization request body or session was lost")
				}
				w.Header().Set("X-Test-Principal", "platform-user")
				w.WriteHeader(http.StatusAccepted)
			}))
			defer cloud.Close()
			target, _ := url.Parse(cloud.URL)
			proxy := httputil.NewSingleHostReverseProxy(target)
			router := mux.NewRouter()
			// Reproduce startup order: builtin auth claims the route first.
			router.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
				t.Error("managed CLI request reached the gateway-local issuer")
				w.Header().Set("X-Test-Principal", "gateway-local-user")
			})
			router.PathPrefix("/").Handler(proxy)
			router.Use(managedCLIAuthRouting(true, proxy))
			req := httptest.NewRequest(http.MethodPost, "https://tenant.example.test"+path+"?state=test-state", strings.NewReader("test-request"))
			req.Header.Set("Cookie", "session=test-cookie")
			req.Header.Set("X-Forwarded-Host", "foreign.example.test")
			req.Header.Set("X-Forwarded-Proto", "http")
			req.Header.Set("Forwarded", "host=foreign.example.test;proto=http")
			req.Header.Set(deviceauth.ManagedInstanceHostHeader, "foreign.example.test")
			req.Header.Set("Connection", "x-forwarded-host, X-Forwarded-Proto, "+deviceauth.ManagedInstanceHostHeader)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusAccepted || rec.Header().Get("X-Test-Principal") != "platform-user" || cloudCalls != 1 {
				t.Fatalf("response=%d principal=%q cloud calls=%d", rec.Code, rec.Header().Get("X-Test-Principal"), cloudCalls)
			}
			if req.Header.Get("X-Forwarded-Host") != "foreign.example.test" {
				t.Error("routing mutated the caller's request")
			}
		})
	}
}

func TestManagedCLIAuthKeepsBrowserAndSelfHostedRoutesLocal(t *testing.T) {
	cases := []struct {
		managed bool
		path    string
	}{
		{true, "/api/auth/signin"}, {true, "/api/auth/exchange"},
		{true, "/auth/cloud-callback"}, {true, "/auth/instance-signout"},
		{true, "/everstack.auth.v1.AuthService/GetSession"},
		{true, "/x/oauth/token"}, {true, "/oauth/token/extra"},
		{true, "/everstack.auth.v1.AuthService/ExchangeDeviceCodeExtra"},
		{false, "/oauth/authorize"}, {false, "/oauth/token"},
		{false, "/.well-known/oauth-authorization-server"},
		{false, "/everstack.auth.v1.AuthService/ApproveDeviceAuthorization"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			router := mux.NewRouter()
			router.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			router.Use(managedCLIAuthRouting(tc.managed, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Error("local route was sent to the cloud CLI issuer")
			})))
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://tenant.example.test"+tc.path, nil))
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status=%d, want local handler", rec.Code)
			}
		})
	}
}

func TestManagedCLIAuthDoesNotFallBackToLocalIssuer(t *testing.T) {
	for _, status := range []int{0, http.StatusUnauthorized, http.StatusBadGateway} {
		router := mux.NewRouter()
		router.HandleFunc("/oauth/token", func(http.ResponseWriter, *http.Request) { t.Error("fell back to local token issuance") })
		var issuer http.Handler
		if status != 0 {
			issuer = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		}
		router.Use(managedCLIAuthRouting(true, issuer))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "https://tenant.example.test/oauth/token", nil))
		want := status
		if want == 0 {
			want = http.StatusServiceUnavailable
		}
		if rec.Code != want {
			t.Fatalf("status=%d, want %d", rec.Code, want)
		}
	}
}

func TestManagedCLIAuthPreservesIngressTLSOrigin(t *testing.T) {
	issuer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-Proto") != "https" {
			t.Error("TLS-terminating ingress lost its HTTPS origin")
		}
	})
	req := httptest.NewRequest(http.MethodPost, "http://tenant.example.test/oauth/token", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	managedCLIAuthRouting(true, issuer)(http.NotFoundHandler()).ServeHTTP(httptest.NewRecorder(), req)
}

func TestManagedCLIAuthRequiresInstanceHost(t *testing.T) {
	issuer := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("hostless request reached issuer") })
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", nil)
	req.Host = ""
	rec := httptest.NewRecorder()
	managedCLIAuthRouting(true, issuer)(http.NotFoundHandler()).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want hostless request denied", rec.Code)
	}
}

// The browser leg of PKCE cannot authenticate on a managed instance host: the
// cloud issuer identifies the browser by the cloud sign-in cookie, which is
// scoped to the cloud app host and never sent to an instance host, so
// /oauth/authorize there only ever redirects back to sign-in and the CLI waits
// forever. Released CLIs fall back to device login (approved on the cloud app,
// where that cookie is present) only when OAuth metadata is absent.
func TestManagedCLIAuthSteersCLIToDeviceLogin(t *testing.T) {
	var server *httptest.Server
	issuer := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/oauth-authorization-server" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                           server.URL,
			"authorization_endpoint":           server.URL + "/oauth/authorize",
			"token_endpoint":                   server.URL + "/oauth/token",
			"grant_types_supported":            []string{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported": []string{"S256"},
		})
	})
	router := mux.NewRouter()
	router.PathPrefix("/").Handler(issuer)
	router.Use(managedCLIAuthRouting(true, issuer))
	server = httptest.NewServer(router)
	defer server.Close()

	_, err := oauthflow.Login(context.Background(), oauthflow.Options{
		APIURL: server.URL,
		OpenBrowser: func(string) error {
			t.Error("managed instance offered browser login, which cannot complete there")
			return errors.New("browser disabled in test")
		},
		HTTPClient: server.Client(),
	})
	if !errors.Is(err, oauthflow.ErrUnavailable) {
		t.Fatalf("login error = %v, want ErrUnavailable so the CLI uses device login", err)
	}
}
