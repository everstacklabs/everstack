package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	cliv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
)

type whoamiCLIHandler struct {
	cliconnect.UnimplementedCLIServiceHandler
	t      *testing.T
	apiKey string
}

func (h whoamiCLIHandler) Whoami(
	_ context.Context,
	req *connect.Request[cliv1.WhoamiRequest],
) (*connect.Response[cliv1.WhoamiResponse], error) {
	h.t.Helper()
	if got := req.Header().Get("x-mf-api-key"); got != h.apiKey {
		h.t.Errorf("x-mf-api-key header = %q, want %q", got, h.apiKey)
	}
	return connect.NewResponse(&cliv1.WhoamiResponse{
		UserId:  "user-1",
		Email:   "owner@example.com",
		OrgId:   "org-1",
		OrgSlug: "example-org",
	}), nil
}

func TestWhoamiWithAPIKeyUsesCLIIdentityEndpoint(t *testing.T) {
	t.Parallel()

	const apiKey = "test-api-key"
	mux := http.NewServeMux()
	cliPath, cliHandler := cliconnect.NewCLIServiceHandler(whoamiCLIHandler{
		t:      t,
		apiKey: apiKey,
	})
	mux.Handle(cliPath, cliHandler)

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	got, err := New(Options{APIURL: server.URL, APIKey: apiKey}).Whoami(context.Background())
	if err != nil {
		t.Fatalf("Whoami() error = %v", err)
	}

	if got.UserID != "user-1" {
		t.Errorf("Whoami().UserID = %q, want %q", got.UserID, "user-1")
	}
	if got.Email != "owner@example.com" {
		t.Errorf("Whoami().Email = %q, want %q", got.Email, "owner@example.com")
	}
	if got.OrgID != "org-1" {
		t.Errorf("Whoami().OrgID = %q, want %q", got.OrgID, "org-1")
	}
	if got.OrgSlug != "example-org" {
		t.Errorf("Whoami().OrgSlug = %q, want %q", got.OrgSlug, "example-org")
	}
}
