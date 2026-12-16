package database

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	"github.com/everstacklabs/everstack/internal/sandbox/dbwire"
	"github.com/spf13/cobra"
)

const (
	testID    = "a0000000-1111-2222-3333-444444444444"
	testToken = "synthetic-test-login"
	hidden    = "sensitive-test-value"
)

func testHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, key := range []string{"EVS_API_URL", "EVS_API_KEY", "EVS_TENANT_ID", "EVS_OUTPUT"} {
		t.Setenv(key, "")
	}
}

func saveProfile(t *testing.T, endpoint string, token credentials.Token) {
	t.Helper()
	cfg := &clicfg.Config{
		ActiveContext: "test",
		Contexts:      map[string]clicfg.Context{"test": {APIURL: endpoint}},
	}
	if err := clicfg.Save(cfg); err != nil {
		t.Fatal(err)
	}
	if err := credentials.Save("test", token); err != nil {
		t.Fatal(err)
	}
}

func testServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	testHome(t)
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	saveProfile(t, server.URL+"/", credentials.Token{AccessToken: testToken})
	return server
}

func command(transport http.RoundTripper, out, stderr io.Writer, args ...string) *cobra.Command {
	root := &cobra.Command{Use: "evs", SilenceErrors: true, SilenceUsage: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(newCommand(transport))
	root.SetArgs(append([]string{"database"}, args...))
	root.SetIn(strings.NewReader(""))
	root.SetOut(out)
	root.SetErr(stderr)
	return root
}

func execute(transport http.RoundTripper, args ...string) (string, string, error) {
	var out, stderr bytes.Buffer
	err := command(transport, &out, &stderr, args...).Execute()
	return out.String(), stderr.String(), err
}

func requirePrivate(t *testing.T, text string) {
	t.Helper()
	for _, s := range []string{testToken, hidden} {
		if strings.Contains(text, s) {
			t.Fatal("command output included private data")
		}
	}
}

func checkRequest(t *testing.T, r *http.Request, method, path string) {
	t.Helper()
	query := ""
	if path == servicesPath && method == http.MethodGet {
		query = "connections=1"
	}
	if r.TLS == nil || r.Method != method || r.URL.Path != path || r.URL.RawQuery != query ||
		r.Header.Get("Authorization") != "Bearer "+testToken {
		t.Error("unexpected request method, path, TLS or bearer authentication")
	}
	for _, key := range []string{"Cookie", "Origin", "X-Evs-Api-Key", "X-Evs-Tenant-Id", "X-Evs-Org-Id"} {
		if _, present := r.Header[http.CanonicalHeaderKey(key)]; present {
			t.Errorf("unexpected %s header", key)
		}
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || len(body) != 0 {
		t.Error("expected an empty request body")
	}
}

func writeCatalog(w http.ResponseWriter, kind string) {
	http.SetCookie(w, &http.Cookie{Name: "session", Value: hidden, Path: "/"})
	fmt.Fprintf(w, `{"can_connect":true,"services":[{"id":%q,"name":"orders","kind":%q,"status":"ready","password":%q,"linked_apps":[%q]}],"extra":%q}`, testID, kind, hidden, hidden, hidden)
}

type forbiddenTransport struct{ t *testing.T }

func (rt forbiddenTransport) RoundTrip(*http.Request) (*http.Response, error) {
	rt.t.Error("an invalid invocation attempted a network request")
	return nil, errors.New("unexpected request")
}

func TestRefuseUnscopedCredentials(t *testing.T) {
	const endpoint = "https://instance.invalid"
	for _, tt := range []struct {
		name, endpoint, override string
		token                    credentials.Token
		flags                    []string
	}{
		{"no login", endpoint, "", credentials.Token{}, nil},
		{"saved API key", endpoint, "", credentials.Token{APIKey: hidden}, nil},
		{"flag API key", endpoint, "", credentials.Token{AccessToken: testToken}, []string{"--api-key", hidden}},
		{"tenant override", endpoint, "", credentials.Token{AccessToken: testToken}, []string{"--tenant-id", hidden}},
		{"cloud override", endpoint, "", credentials.Token{AccessToken: testToken, CloudURL: "https://cloud.invalid"}, []string{"--api-url", "https://" + hidden + ".invalid"}},
		{"instance override", endpoint, "https://elsewhere.invalid", credentials.Token{AccessToken: testToken}, nil},
		{"no saved instance", "", endpoint, credentials.Token{AccessToken: testToken}, nil},
		{"HTTP", "http://localhost:1234", "", credentials.Token{AccessToken: testToken}, nil},
		{"WS", "ws://localhost:1234", "", credentials.Token{AccessToken: testToken}, nil},
		{"userinfo", "https://user:" + hidden + "@instance.invalid", "", credentials.Token{AccessToken: testToken}, nil},
		{"query", endpoint + "?token=" + hidden, "", credentials.Token{AccessToken: testToken}, nil},
		{"fragment", endpoint + "#" + hidden, "", credentials.Token{AccessToken: testToken}, nil},
		{"path", endpoint + "/elsewhere", "", credentials.Token{AccessToken: testToken}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testHome(t)
			saveProfile(t, tt.endpoint, tt.token)
			t.Setenv("EVS_API_URL", tt.override)
			out, stderr, err := execute(forbiddenTransport{t}, append([]string{"list"}, tt.flags...)...)
			if err == nil || out != "" || stderr != "" {
				t.Fatal("expected a local failure with no output")
			}
			requirePrivate(t, err.Error())
		})
	}
}

func TestListRequiresConnectionCatalog(t *testing.T) {
	s := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		checkRequest(t, r, http.MethodGet, servicesPath)
		fmt.Fprintf(w, `{"services":[{"id":%q,"name":"orders","kind":"postgres","status":"ready"}]}`, testID)
	})
	out, _, err := execute(s.Client().Transport, "list", "--output", "json")
	if err == nil || strings.Contains(out, "orders") {
		t.Fatal("listed a legacy catalog without connection permission metadata")
	}
}

func TestListOnlyShowsPublicFields(t *testing.T) {
	s := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		checkRequest(t, r, http.MethodGet, servicesPath)
		writeCatalog(w, "postgres")
	})
	for _, format := range []string{"table", "json", "yaml"} {
		out, stderr, err := execute(s.Client().Transport, "list", "--output", format)
		if err != nil || stderr != "" {
			t.Fatalf("%s: %v", format, err)
		}
		requirePrivate(t, out)
		for _, field := range []string{testID, "orders", "postgres", "ready"} {
			if !strings.Contains(out, field) {
				t.Errorf("%s missing %s", format, field)
			}
		}
		if format == "json" {
			var result catalog
			if json.Unmarshal([]byte(out), &result) != nil || !result.CanConnect || len(result.Services) != 1 {
				t.Fatal("expected public catalog JSON with connection permission")
			}
		}
	}
}

func TestProxyRejectsUnusableCatalog(t *testing.T) {
	const row = `{"id":"` + testID + `","name":"orders","kind":"postgres","status":"ready"}`
	for _, tt := range []struct{ name, body, message string }{
		{"missing permission", `{"services":[` + row + `]}`, "permission"},
		{"permission denied", `{"can_connect":false,"services":[` + row + `]}`, "permission"},
		{"unready", `{"can_connect":true,"services":[` + strings.Replace(row, "ready", "provisioning", 1) + `]}`, "not ready"},
		{"missing", `{"can_connect":true,"services":[]}`, "not found"},
		{"ambiguous", `{"can_connect":true,"services":[` + row + "," + row + `]}`, "ambiguous"},
		{"invalid ID", `{"can_connect":true,"services":[` + strings.Replace(row, testID, "../admin", 1) + `]}`, "invalid"},
		{"invalid kind", `{"can_connect":true,"services":[` + strings.Replace(row, "postgres", hidden, 1) + `]}`, "invalid"},
		{"control bytes", `{"can_connect":true,"services":[` + strings.Replace(row, "ready", `ready\u001b[0m`, 1) + `]}`, "invalid"},
		{"malformed", `{"services":[]}` + hidden, "invalid"},
		{"oversized", `{"services":[]}` + strings.Repeat(" ", maxCatalog), "invalid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := testServer(t, func(w http.ResponseWriter, r *http.Request) {
				checkRequest(t, r, http.MethodGet, servicesPath)
				io.WriteString(w, tt.body)
			})
			out, stderr, err := execute(s.Client().Transport, "proxy", "orders")
			if err == nil || !strings.Contains(err.Error(), tt.message) || out != "" || stderr != "" {
				t.Fatalf("expected %q, got %v", tt.message, err)
			}
			requirePrivate(t, err.Error())
		})
	}
}

func TestSwitchingProfilesBlocksExistingClient(t *testing.T) {
	testHome(t)
	saveProfile(t, "https://saved.invalid", credentials.Token{AccessToken: testToken})
	api, err := newClient(&cobra.Command{}, forbiddenTransport{t})
	if err != nil {
		t.Fatal(err)
	}
	saveProfile(t, "https://changed.invalid", credentials.Token{AccessToken: hidden})
	if err := api.request(t.Context(), http.MethodGet, "", &catalog{}); err == nil {
		t.Fatal("a previous proxy used a replacement login")
	}
}

func TestRefreshWithScopedClient(t *testing.T) {
	var requests atomic.Int32
	s := testServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Cookie") != "" {
			t.Error("cookie propagated between requests")
		}
		switch r.URL.Path {
		case "/.well-known/oauth-authorization-server":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: hidden, Path: "/"})
			fmt.Fprintf(w, `{"authorization_endpoint":"https://%s/oauth/authorize","token_endpoint":"https://%s/oauth/token","grant_types_supported":["authorization_code","refresh_token"],"code_challenge_methods_supported":["S256"]}`, r.Host, r.Host)
		case "/oauth/token":
			if r.Method != http.MethodPost || r.FormValue("refresh_token") != hidden {
				t.Error("expected a refresh grant")
			}
			fmt.Fprintf(w, `{"access_token":%q,"refresh_token":"rotated","token_type":"Bearer","expires_in":900}`, testToken)
		case servicesPath:
			checkRequest(t, r, http.MethodGet, servicesPath)
			writeCatalog(w, "redis")
		default:
			t.Error("unexpected refresh request")
			http.Error(w, hidden, http.StatusBadRequest)
		}
	})
	saveProfile(t, s.URL, credentials.Token{AccessToken: "expired", RefreshToken: hidden, ExpiresAt: time.Now().Add(-time.Hour)})
	out, stderr, err := execute(s.Client().Transport, "list")
	if err != nil || requests.Load() != 3 {
		t.Fatalf("refresh: %v (%d requests)", err, requests.Load())
	}
	requirePrivate(t, out+stderr)
}

func TestRefuseRedirectsAndPrivateErrors(t *testing.T) {
	for _, phase := range []string{"catalog", "probe", "connect", "refresh", "forbidden"} {
		t.Run(phase, func(t *testing.T) {
			s := testServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirected" {
					t.Error("client followed an authenticated redirect")
					w.WriteHeader(http.StatusTeapot)
					return
				}
				if phase == "probe" && r.URL.Path == servicesPath {
					writeCatalog(w, "redis")
					return
				}
				if phase == "forbidden" {
					http.Error(w, hidden, http.StatusForbidden)
					return
				}
				w.Header().Set("Location", "/redirected?token="+hidden)
				http.Error(w, hidden, http.StatusTemporaryRedirect)
			})
			var err error
			var out, stderr string
			switch phase {
			case "connect":
				api, e := newClient(&cobra.Command{}, s.Client().Transport)
				if e != nil {
					t.Fatal(e)
				}
				_, _, err = api.dial(t.Context(), service{ID: testID, Kind: "redis"})
			case "probe":
				out, stderr, err = execute(s.Client().Transport, "proxy", "orders")
			default:
				if phase == "refresh" {
					saveProfile(t, s.URL, credentials.Token{AccessToken: "expired", RefreshToken: hidden, ExpiresAt: time.Now().Add(-time.Hour)})
				}
				out, stderr, err = execute(s.Client().Transport, "list")
			}
			if err == nil || out != "" || stderr != "" {
				t.Fatal("expected a redacted error before any output")
			}
			requirePrivate(t, err.Error())
		})
	}
}

func TestWebSocketRequiresProtocolAndBoundedBinaryWelcome(t *testing.T) {
	const protocol = "evs.database.v1.redis"
	for _, tt := range []struct {
		name, selected string
		typ            websocket.MessageType
		size           int
		valid          bool
	}{
		{"missing protocol", "", websocket.MessageBinary, 1, false},
		{"wrong protocol case", "EVS.DATABASE.V1.REDIS", websocket.MessageBinary, 1, false},
		{"text", protocol, websocket.MessageText, 1, false},
		{"empty", protocol, websocket.MessageBinary, 0, false},
		{"oversize", protocol, websocket.MessageBinary, dbwire.MaxWelcomeSize + 1, false},
		{"minimum", protocol, websocket.MessageBinary, 1, true},
		{"maximum", protocol, websocket.MessageBinary, dbwire.MaxWelcomeSize, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := testServer(t, func(w http.ResponseWriter, r *http.Request) {
				checkRequest(t, r, http.MethodGet, servicesPath+"/"+testID+"/connect")
				if r.Header.Get("Sec-WebSocket-Protocol") != protocol {
					t.Error("missing requested protocol")
				}
				// Accept normally echoes the client's casing for a match.
				if tt.selected != "" {
					w.Header().Set("Sec-WebSocket-Protocol", tt.selected)
				}
				ws, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer ws.CloseNow()
				_ = ws.Write(r.Context(), tt.typ, bytes.Repeat([]byte("x"), tt.size))
			})
			api, err := newClient(&cobra.Command{}, s.Client().Transport)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			ws, welcome, err := api.dial(ctx, service{ID: testID, Kind: "redis"})
			if ws != nil {
				defer ws.CloseNow()
			}
			if (err == nil) != tt.valid || (tt.valid && len(welcome) != tt.size) {
				t.Fatalf("welcome length = %d, err = %v", len(welcome), err)
			}
		})
	}
}

func TestRejectUntrustedTLS(t *testing.T) {
	testServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("sent a request despite an untrusted TLS certificate")
	})
	transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool()}}
	defer transport.CloseIdleConnections()
	out, stderr, err := execute(transport, "list")
	if err == nil || out != "" || stderr != "" {
		t.Fatal("expected local TLS failure")
	}
	requirePrivate(t, err.Error())
}
