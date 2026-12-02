package retention

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/gorilla/mux"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestZeroRetentionHTTP(t *testing.T) {
	SetResolver(func(context.Context) (bool, error) { return true, nil })
	t.Cleanup(func() { SetResolver(nil) })
	for _, path := range []string{"/v1/agents/sessions", "/v1/memory/collections", "/v1/storage/upload", "/v1/responses", "/openai/v1/responses", "/v1/images/generations", "/mcp", "/webhooks/github", "/api/public/otel/v1/traces", "/debug/pprof/heap", "/everstack.agents.v1.AgentsService/Run", "/everstack.new.v1.NewService/Write", "/everstack.auth.v1.AuthService/SaveContent", "/everstack.providers.v1.ProvidersService/SaveConfigYAML"} {
		t.Run(path, func(t *testing.T) {
			called := false
			h := WrapHTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
			for _, method := range []string{http.MethodPost, http.MethodGet} {
				w := httptest.NewRecorder()
				r := httptest.NewRequest(method, path, strings.NewReader("private-canary"))
				r.Header.Set("X-Zero-Data-Retention", "false")
				h.ServeHTTP(w, r)
				if called || w.Code < 400 || strings.Contains(w.Body.String(), "private-canary") {
					t.Fatalf("unsafe result: called=%v code=%d body=%s", called, w.Code, w.Body.String())
				}
			}
		})
	}
	for _, path := range []string{"/v1/chat/completions", "/openai/v1/chat/completions", "/v1/embeddings", "/v1/moderations", "/v1/rerank"} {
		called := false
		h := WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(204) }))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		if !called || w.Code != 204 || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("stateless route blocked: %s", path)
		}
	}
	SetResolver(nil)
	w := httptest.NewRecorder()
	WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, httptest.NewRequest("POST", "/v1/storage/upload", nil))
	if w.Code != 204 || w.Header().Get("Cache-Control") != "" {
		t.Fatal("default mode changed")
	}
}

func TestZeroRetentionProtectsMuxSubroutersAndGRPC(t *testing.T) {
	SetResolver(func(context.Context) (bool, error) { return true, nil })
	t.Cleanup(func() { SetResolver(nil) })
	const procedure = "/everstack.agents.v1.AgentsService/Test"
	router := mux.NewRouter()
	router.Use(WrapHTTP)
	handler := connect.NewUnaryHandler(procedure, func(_ context.Context, r *connect.Request[wrapperspb.StringValue]) (*connect.Response[wrapperspb.StringValue], error) {
		t.Error("stateful handler reached")
		return connect.NewResponse(r.Msg), nil
	})
	router.PathPrefix("/everstack.agents.v1.AgentsService").Subrouter().PathPrefix("").Handler(handler)
	server := httptest.NewServer(router)
	defer server.Close()
	for _, opts := range [][]connect.ClientOption{nil, {connect.WithGRPC()}, {connect.WithGRPCWeb()}} {
		client := connect.NewClient[wrapperspb.StringValue, wrapperspb.StringValue](server.Client(), server.URL+procedure, opts...)
		_, err := client.CallUnary(t.Context(), connect.NewRequest(wrapperspb.String("private-canary")))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("got %v", err)
		}
	}
}

func TestZeroRetentionPreflight(t *testing.T) {
	SetResolver(func(context.Context) (bool, error) { return true, nil })
	t.Cleanup(func() { SetResolver(nil) })
	reached := false
	h := WrapHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = true; w.WriteHeader(204) }))
	r := httptest.NewRequest(http.MethodOptions, "/v1/chat/completions", nil)
	r.Header.Set("Access-Control-Request-Method", "POST")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if !reached || w.Code != 204 {
		t.Fatal("supported CORS preflight rejected")
	}
}
