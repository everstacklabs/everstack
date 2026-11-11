package org

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	orgv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/org/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/org/v1/orgconnect"
	"github.com/spf13/cobra"
)

type testOrganizationHandler struct {
	orgconnect.UnimplementedOrganizationServiceHandler
}

func (testOrganizationHandler) ListOrganizations(
	context.Context,
	*connect.Request[orgv1.ListOrganizationsRequest],
) (*connect.Response[orgv1.ListOrganizationsResponse], error) {
	return connect.NewResponse(&orgv1.ListOrganizationsResponse{Organizations: []*orgv1.OrganizationWithRole{
		{
			Organization: &orgv1.Organization{Id: "org-a-id", Slug: "org-a", Name: "Organization A"},
			Role:         orgv1.MemberRole_MEMBER_ROLE_OWNER,
		},
	}}), nil
}

func TestSwitchRefusesOrganizationMissingFromServerList(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("EVS_API_URL", "")
	t.Setenv("EVS_API_KEY", "")
	t.Setenv("EVS_TENANT_ID", "")
	t.Setenv("EVS_ORG", "")
	t.Setenv("EVS_OUTPUT", "")

	if err := clicfg.Save(&clicfg.Config{
		ActiveContext: "dev",
		Contexts: map[string]clicfg.Context{
			"dev": {APIURL: "https://old.example", OrgSlug: "org-a"},
		},
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}
	originalToken := credentials.Token{
		APIKey:  "TEST_API_KEY",
		OrgID:   "org-a-id",
		OrgSlug: "org-a",
	}
	if err := credentials.Save("dev", originalToken); err != nil {
		t.Fatalf("save credentials: %v", err)
	}

	mux := http.NewServeMux()
	path, handler := orgconnect.NewOrganizationServiceHandler(testOrganizationHandler{})
	mux.Handle(path, handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetArgs([]string{
		"--api-url", server.URL,
		"--api-key", "test-key",
		"org", "switch", "org-b",
	})
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	err := root.ExecuteContext(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not available to the logged-in user") {
		t.Fatalf("switch error = %v, want unavailable organization error", err)
	}

	cfg, err := clicfg.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if got := cfg.ActiveCtx().OrgSlug; got != "org-a" {
		t.Fatalf("configured org = %q, want org-a", got)
	}
	token, err := credentials.Load("dev")
	if err != nil {
		t.Fatalf("load credentials: %v", err)
	}
	if token.OrgID != originalToken.OrgID || token.OrgSlug != originalToken.OrgSlug {
		t.Fatalf("credentials changed to org id %q slug %q", token.OrgID, token.OrgSlug)
	}
}

func TestMapOrgErrorSaysTheServiceTakesNeitherCredential(t *testing.T) {
	got := mapOrgError(connect.NewError(connect.CodeUnauthenticated, errors.New("Invalid authorization token; use x-evs-api-key"))).Error()
	if !strings.Contains(got, "not available from the CLI yet") || strings.Contains(got, "EVS_API_KEY") {
		t.Fatalf("unexpected message: %q", got)
	}
	// Other errors keep the standard mapping.
	if got := mapOrgError(connect.NewError(connect.CodeNotFound, errors.New("no such org"))).Error(); !strings.Contains(got, "not found") {
		t.Fatalf("unexpected message: %q", got)
	}
}
