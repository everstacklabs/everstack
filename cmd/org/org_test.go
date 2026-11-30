package org

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	orgv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/org/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/org/v1/orgconnect"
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

func TestMapOrgErrorPointsAtLoginAndServerVersion(t *testing.T) {
	got := mapOrgError(connect.NewError(connect.CodeUnauthenticated, errors.New("Invalid authorization token; use x-evs-api-key"))).Error()
	if !strings.Contains(got, "evs login") || !strings.Contains(got, "dashboard") || strings.Contains(got, "EVS_API_KEY") {
		t.Fatalf("unexpected message: %q", got)
	}
	if got := mapOrgError(connect.NewError(connect.CodeNotFound, errors.New("no such org"))).Error(); !strings.Contains(got, "not found") {
		t.Fatalf("unexpected message: %q", got)
	}
}

func TestWritesAndSwitchDoNotCallTheServer(t *testing.T) {
	for _, args := range [][]string{
		{"create", "Acme"}, {"switch", "acme"},
		{"members", "invite", "a@example.com"}, {"members", "remove", "u1"}, {"members", "role", "u1", "admin"},
	} {
		cmd := New()
		cmd.SetArgs(args)
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("%v: expected guidance, got success", args)
		}
		msg := err.Error()
		if !strings.Contains(msg, "dashboard") && !strings.Contains(msg, "evs login") {
			t.Fatalf("%v: message does not say what to do: %q", args, msg)
		}
	}
}
