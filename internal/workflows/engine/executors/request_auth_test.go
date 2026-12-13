package executors

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

func TestRequestCredentials(t *testing.T) {
	for _, tt := range []struct{ kind, metadata, header, wire string }{
		{"bearer", "fixture-token", "Authorization", "Bearer fixture-token"},
		{"basic", "user:fixture-token", "Authorization", "Basic " + base64.StdEncoding.EncodeToString([]byte("user:fixture-token"))},
		{"header", "fixture-token", "X-Service", "fixture-token"},
	} {
		t.Run(tt.kind, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get(tt.header) != tt.wire {
					t.Error("credential missing")
				}
				if r.URL.Path == "/go" {
					http.Redirect(w, r, "/next", http.StatusFound)
					return
				}
				fmt.Fprintf(w, `{"reply":"ok","echo":%q,"password":"fixture-token"}`, tt.wire)
			}))
			defer srv.Close()
			// Test-local CA and listener. Keep the production client untouched
			// outside this serial test, with transport guard tests elsewhere.
			original := httpNodeClient
			httpNodeClient = srv.Client()
			defer func() { httpNodeClient = original }()
			n := httpNode(srv.URL + "/go")
			auth := map[string]any{"metadataKey": "partner", "type": tt.kind}
			if tt.kind == "header" {
				auth["header"] = tt.header
			}
			n.Config["authentication"] = auth
			ec := engine.NewExecutionContext()
			if _, err := buildRequest(n, ec, false); err == nil {
				t.Fatal("accepted missing credential")
			}
			ec.Metadata["partner"] = tt.metadata
			res := executeRequest(context.Background(), n, ec, false)
			if res.Error != nil {
				t.Fatal(res.Error)
			}
			body := res.Output["body"].(string)
			if strings.Contains(body, tt.wire) || strings.Contains(body, "fixture-token") || !strings.Contains(body, "redacted") || !strings.Contains(body, "ok") {
				t.Fatal("did not redact credential from response before mapping")
			}
		})
	}
}

func TestRequestCredentialsRejectConflictAndUnsafeDestinations(t *testing.T) {
	for name, apply := range map[string]func(map[string]any, map[string]any){
		"user info":     func(n, a map[string]any) { n["url"] = "https://user:pass@example.com/search" },
		"protocol":      func(n, a map[string]any) { n["url"] = "http://example.com/search" },
		"mapped origin": func(n, a map[string]any) { n["url"] = "https://{{$var.host}}/search" },
		"unsupported":   func(n, a map[string]any) { a["type"] = "query" },
		"literal":       func(n, a map[string]any) { a["value"] = "do not save" },
		"duplicate":     func(n, a map[string]any) { n["headers"] = map[string]any{"authORIzation": "fixed"} },
		"blank":         func(n, a map[string]any) { a["metadataKey"] = " " },
		"bad header":    func(n, a map[string]any) { a["type"] = "header"; a["header"] = "Host" },
		"bad metadata":  func(n, a map[string]any) { a["metadataKey"] = "invalid" },
	} {
		t.Run(name, func(t *testing.T) {
			n := httpNode("https://example.com/items")
			auth := map[string]any{"type": "bearer", "metadataKey": "partner"}
			n.Config["authentication"] = auth
			apply(n.Config, auth)
			ec := engine.NewExecutionContext()
			ec.Metadata["partner"] = "secret-value"
			ec.Metadata["invalid"] = "secret-value\r\nX-Another: key"
			ec.SetVariable("host", "example.com")
			if _, err := buildRequest(n, ec, false); err == nil || strings.Contains(err.Error(), "secret-value") {
				t.Fatal("accepted invalid credential or leaked value")
			}
		})
	}
}

func TestHeaderRedirectIsOriginScoped(t *testing.T) {
	var hits atomic.Int32
	other := requestServer(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1) })
	srv := requestServer(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other, http.StatusFound) })
	n := httpNode(srv)
	n.Config["headers"] = map[string]any{"X-Private": "sample-value"}
	res := executeRequest(context.Background(), n, engine.NewExecutionContext(), false)
	if res.Error == nil || hits.Load() != 0 {
		t.Fatal("request forwarded across a different origin")
	}
}

func TestConnectedHTTPToolOwnsOnlyDeclaredFields(t *testing.T) {
	n := configuredTool("httpRequest")
	cfg := n.Config["settings"].(map[string]any)
	ec := engine.NewExecutionContext()
	ec.SetVariable("origin", "https://example.com")
	e := AgentExecutor{}
	for _, endpoint := range []string{"{{$var.origin}}/search", "https://example.com/?key=fixed", "https://example.com/query?p%61ge=1"} {
		cfg["url"] = endpoint
		if _, err := e.newConnectedTool(n, ec); err == nil {
			t.Fatalf("accepted %s", endpoint)
		}
	}
	cfg["url"] = "https://example.com"
	cfg["pagination"] = map[string]any{"mode": "page", "parameter": "page"}
	if _, err := e.newConnectedTool(n, ec); err == nil {
		t.Fatal("accepted model pagination collision")
	}
	delete(cfg, "pagination")
	cfg["url"] = "https://example.com/find?{{$var.param}}=fixed"
	ec.SetVariable("param", "key")
	tool, err := e.newConnectedTool(n, ec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tool.Execute(context.Background(), map[string]any{"key": "value"}); err == nil || !strings.Contains(err.Error(), "already set") {
		t.Fatalf("dynamic key was not protected: %v", err)
	}
}
