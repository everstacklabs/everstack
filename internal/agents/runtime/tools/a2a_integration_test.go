package tools_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	a2aserver "github.com/everstacklabs/everstack/internal/a2a/server"
	"github.com/everstacklabs/everstack/internal/agents/runtime/tools"
	"github.com/gorilla/mux"
)

type a2aRouter struct{ *mux.Router }

func (r a2aRouter) HandleFunc(path string, fn http.HandlerFunc) { r.Router.HandleFunc(path, fn) }

type a2aTestAuth struct{}

func (a2aTestAuth) AuthenticateKey(r *http.Request) (string, string, bool) {
	return "tenant-a", "key-a", r.Header.Get("Authorization") == "Bearer fixture-token"
}

type a2aTestLookup struct{}

func (a2aTestLookup) GetAgent(_ context.Context, tenant, agent string) (string, string, bool, error) {
	return "Fixture bot", "", tenant == "tenant-a" && agent == "bot", nil
}

type a2aTestRunner struct{ fail bool }

func (r a2aTestRunner) Run(_ context.Context, tenant, agent, message string) (string, error) {
	if tenant != "tenant-a" || agent != "bot" {
		return "", errors.New("unexpected tenant or agent")
	}
	if r.fail {
		return "", errors.New("fixture failure")
	}
	return "reply: " + message, nil
}

// Exercise the actual inbound codec, authentication and tenant lookup through
// the public synthetic-tool interceptor, rather than agreeing with a hand-made
// response fixture alone. No model call, external service or database is used.
func TestA2AClientToEverstackServer(t *testing.T) {
	for _, fail := range []bool{false, true} {
		server := a2aserver.New(a2aserver.Deps{Auth: a2aTestAuth{}, Agents: a2aTestLookup{}, Runner: a2aTestRunner{fail: fail}})
		router := a2aRouter{mux.NewRouter()}
		server.Mount(router)
		remote := httptest.NewTLSServer(router)
		interceptor := tools.NewToolInterceptor(nil)
		interceptor.RegisterHandler(&tools.A2ACallHandler{HTTPClient: remote.Client()})
		out, err := interceptor.ExecuteSyntheticTool(context.Background(), "call_external_agent", `{"endpoint":"`+remote.URL+`/a2a/agents/bot","auth_token":"fixture-token","message":"hello"}`)
		remote.Close()
		if fail {
			var taskErr *tools.A2ATaskError
			if !errors.As(err, &taskErr) || taskErr.State != "failed" || taskErr.TaskID == "" || taskErr.ContextID == "" || out != "" {
				t.Fatalf("lost failed task: %q, %v", out, err)
			}
		} else if err != nil || out != "reply: hello" {
			t.Fatalf("client/server incompatibility: %q, %v", out, err)
		}
	}
}
