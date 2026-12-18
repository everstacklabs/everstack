package serve

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The fail-closed contract (plan 6.3, risk 7): a gateway without the scoped
// routes never returns data to a scoped path. The console renders a scoped
// answer only when it is a 2xx JSON body that echoes the scope, or a 2xx
// event stream; an old gateway's answer to every scoped path, for every
// caller and method, must be neither.
//
// The stub half runs here: this branch's gateway router with the switch off
// (the route table an old gateway has), served over real HTTP. The master
// half runs the same test in a checkout of master, where it writes master's
// answers with EVS_SCOPE_CONTRACT_WRITE; this branch then compares them with
// EVS_SCOPE_CONTRACT_MASTER. The file uses only helpers master has.

var scopeContractPaths = []string{"resolve", "logs/list", "logs/count", "logs/stream", "instance-logs/list",
	"instance-logs/count", "activity/list", "metrics/series", "usage/list"}

type scopeContractAnswer struct {
	Caller, Tenant, Method, Path string
	Code                         int
	Type, Cache, Body            string
}

// stubOldGateway serves the Hosting router with the scoped routes off. A
// request context does not cross a connection, so a stub front sets the
// caller from test headers before the router runs.
func stubOldGateway(t *testing.T) *httptest.Server {
	t.Helper()
	router := productionHostingRouter(nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		name, tenant := r.Header.Get("X-Contract-Caller"), r.Header.Get("X-Contract-Tenant")
		for _, c := range hostingCallers {
			if c.name == name {
				ctx = c.context(ctx, tenant)
			}
		}
		router.ServeHTTP(w, r.WithContext(ctx))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func oldGatewayScopeAnswers(t *testing.T) []scopeContractAnswer {
	t.Helper()
	srv := stubOldGateway(t)
	callers := []string{"unauthenticated"}
	for _, c := range hostingCallers {
		callers = append(callers, c.name)
	}
	var out []scopeContractAnswer
	for _, caller := range callers {
		for _, tenant := range []string{"one", "two", "unlisted"} {
			for _, method := range []string{http.MethodPost, http.MethodGet} {
				for _, p := range scopeContractPaths {
					url := srv.URL + "/v1/hosting/scopes/" + p
					var body io.Reader
					if method == http.MethodPost {
						body = strings.NewReader(`{"project":"shop"}`)
					} else {
						url += "?project=shop"
					}
					req, err := http.NewRequestWithContext(context.Background(), method, url, body)
					require.NoError(t, err)
					if method == http.MethodPost {
						req.Header.Set("Content-Type", "application/json")
					}
					req.Header.Set("X-Contract-Caller", caller)
					req.Header.Set("X-Contract-Tenant", tenant)
					resp, err := srv.Client().Do(req)
					require.NoError(t, err)
					raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
					require.NoError(t, err)
					require.NoError(t, resp.Body.Close())
					out = append(out, scopeContractAnswer{Caller: caller, Tenant: tenant, Method: method, Path: p, Code: resp.StatusCode,
						Type: resp.Header.Get("Content-Type"), Cache: resp.Header.Get("Cache-Control"), Body: string(raw)})
				}
			}
		}
	}
	return out
}

// requireScopeFailsClosed is the console's rule from the other side.
func requireScopeFailsClosed(t *testing.T, a scopeContractAnswer) {
	t.Helper()
	require.NotContains(t, a.Type, "text/event-stream", "%+v", a)
	var echo struct {
		Scope *json.RawMessage `json:"scope"`
	}
	if a.Code >= 200 && a.Code < 300 && json.Unmarshal([]byte(a.Body), &echo) == nil {
		require.Nil(t, echo.Scope, "an old gateway echoed a scope: %+v", a)
	}
	require.False(t, a.Code >= 200 && a.Code < 300 && strings.Contains(a.Type, "json"), "an old gateway answered JSON: %+v", a)
}

func TestHostingScopesOldGatewayContract(t *testing.T) {
	answers := oldGatewayScopeAnswers(t)
	require.Len(t, answers, (len(hostingCallers)+1)*3*2*len(scopeContractPaths))
	codes := map[int]int{}
	for _, a := range answers {
		requireScopeFailsClosed(t, a)
		codes[a.Code]++
	}
	t.Logf("old gateway status codes over %d scoped requests: %v", len(answers), codes)
	if path := os.Getenv("EVS_SCOPE_CONTRACT_WRITE"); path != "" {
		data, err := json.MarshalIndent(answers, "", " ")
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, data, 0o600))
	}
	path := os.Getenv("EVS_SCOPE_CONTRACT_MASTER")
	if path == "" {
		t.Log("EVS_SCOPE_CONTRACT_MASTER is unset: compared with this branch's switched-off router only")
		return
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var master []scopeContractAnswer
	require.NoError(t, json.Unmarshal(data, &master))
	require.Len(t, master, len(answers))
	for i, a := range master {
		requireScopeFailsClosed(t, a)
		require.Equal(t, a, answers[i], "this branch, switched off, answers as master")
	}
}
