package v1

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

// EVS-309 review: when a device JWT arrives in x-evs-api-key, the tenant
// middleware has already installed the membership user and the instance id
// as TenantID. The org must come from the token, not from that instance id.
func TestResolveAPIKeyContext_JWTInAPIKeyHeaderUsesTokenOrg(t *testing.T) {
	mgr, err := deviceauth.NewTokenManager([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	const org, instance = "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
	tok, err := mgr.Issue(deviceauth.Identity{UserID: "user-1", OrganizationID: org, InstanceID: instance, ClientID: "ewt"})
	if err != nil {
		t.Fatal(err)
	}
	s := &CLIServer{deviceTokens: mgr}
	ctx := contextkeys.WithTenantID(contextkeys.WithUserID(context.Background(), "user-1"), instance)
	hdr := http.Header{}
	hdr.Set("x-evs-api-key", tok)
	ak, err := s.resolveAPIKeyContext(ctx, hdr)
	if err != nil {
		t.Fatal(err)
	}
	if ak.OrgID != org {
		t.Fatalf("OrgID = %q, want the token's organization %q (not the instance id)", ak.OrgID, org)
	}
}
