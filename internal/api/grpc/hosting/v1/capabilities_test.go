package v1

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/lib/access"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	hostingpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/jmoiron/sqlx"
)

func TestHostingCapabilitiesNeverGrantCustomerGatewayOperatorAccess(t *testing.T) {
	t.Parallel()

	server := CreateServerWithDeps(context.Background(), nil, nil, Config{
		BaseDomain:     "sites.example",
		AllowAnonymous: true,
	})
	server.SetEdgeEnforcementConfigured(true)
	response, err := server.GetHostingCapabilities(
		context.Background(),
		connect.NewRequest(&hostingpb.HostingCapabilitiesRequest{}),
	)
	if err != nil {
		t.Fatalf("GetHostingCapabilities() error = %v", err)
	}
	if response.Msg.GetCanOperate() {
		t.Fatal("customer gateway unexpectedly grants operator access")
	}
	if response.Msg.GetBaseDomain() != "sites.example" {
		t.Fatalf("base domain = %q", response.Msg.GetBaseDomain())
	}
	if !response.Msg.GetAnonymousPublishingEnabled() ||
		!response.Msg.GetEdgeEnforcementConfigured() {
		t.Fatalf("capabilities = %#v", response.Msg)
	}
}

func TestSharedZoneKeepsSiteNamesSeparate(t *testing.T) {
	prod := CreateServerWithDeps(context.Background(), nil, nil, Config{HostLabelSuffix: "-site"})
	dev := CreateServerWithDeps(context.Background(), nil, nil, Config{ReservedHostLabelSuffix: "-site"})
	resp, err := prod.GetHostingCapabilities(context.Background(), nil)
	if err != nil || resp.Msg.GetHostLabelSuffix() != "-site" || prod.siteURL("demo") != "https://demo-site.evs.run" {
		t.Fatal("public address does not match configured route")
	}
	if !prod.validSiteSlug(strings.Repeat("x", 58)) || prod.validSiteSlug(strings.Repeat("x", 59)) ||
		prod.validSiteSlug("publish-control") || dev.validSiteSlug("demo-site") ||
		!dev.validSiteSlug("demo") || dev.siteURL("demo") != "https://demo.evs.run" {
		t.Fatal("invalid shared zone routing boundary")
	}
}

func TestManagedSitesRequireVerifiedMemberPermissionInShadow(t *testing.T) {
	s := CreateServerWithDeps(t.Context(), &sqlx.DB{}, &cleanupObjectStore{}, Config{RequireMemberPermissions: true})
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "instance"), "user"))
	d := entryaccess.Decision{UserID: "user", InstanceID: "instance", Mode: entryaccess.Shadow, Known: true, Allowed: true, Perms: access.Set{"sites.read": {}}}
	viewer := entryaccess.WithDecision(ctx, d)
	if err := s.readyFor(viewer, "sites.read"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PublishSite(viewer, nil); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("viewer can publish")
	}
	if _, err := s.DeleteSiteVersion(viewer, nil); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatal("viewer can delete versions")
	}
	for _, other := range []context.Context{ctx, contextkeys.WithTenantID(viewer, "other"), contextkeys.WithUserID(viewer, "other")} {
		if err := s.readyFor(other, "sites.read"); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Error("accepted unbound decision")
		}
	}
}
