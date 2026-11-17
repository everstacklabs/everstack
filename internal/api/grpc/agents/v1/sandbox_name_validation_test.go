package v1

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

func TestCreateSandboxRejectsNamesThatAreSandboxIdentifiers(t *testing.T) {
	s := &Server{sandboxMgr: &sandbox.SandboxManager{}}
	for _, name := range []string{"sbx_other-tenant", "AbCdEf23"} {
		t.Run(name, func(t *testing.T) {
			_, err := s.CreateSandbox(verifiedTenantCtx("tenant-a"), connect.NewRequest(&agentspb.CreateSandboxRequest{Name: name}))
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Fatalf("CreateSandbox(%q) error = %v, want InvalidArgument", name, err)
			}
		})
	}
}

func TestRESTCreateSandboxRejectsNamesThatAreSandboxIdentifiers(t *testing.T) {
	s := &Server{sandboxMgr: &sandbox.SandboxManager{}}
	for _, tc := range []struct {
		name string
		body string
		call func(http.ResponseWriter, *http.Request)
	}{
		{name: "legacy JSON", body: `{"name":"sbx_other-tenant"}`, call: func(w http.ResponseWriter, r *http.Request) { s.handleCreateSandbox(w, r, nil) }},
		{name: "Connect JSON", body: `{"name":"AbCdEf23"}`, call: s.handleCreateSandboxConnect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/sandbox", strings.NewReader(tc.body)).WithContext(verifiedTenantCtx("tenant-a"))
			rec := httptest.NewRecorder()
			tc.call(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
			}
		})
	}
}
