package v1

import (
	"connectrpc.com/connect"
	"context"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
	"testing"
)

func TestAPIKeyMetadataNeverReturnsAuthenticationDigest(t *testing.T) {
	caps, _ := apikey.PermissionCapabilities("restricted", []string{"models.read"})
	out := &pb.ApiKey{Hash: "private digest"}
	applyKeyMetadata(out, apikeyq.APIKeyReadModel{Hash: "private digest", Surfaces: caps, RequestsMonth: 42})
	if out.Hash != "" || out.Permissions.Mode != pb.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_RESTRICTED || out.RequestsMonth != 42 {
		t.Fatalf("wrong metadata: %+v", out)
	}
}
func TestPermissionChangesRejectUnknownModeAndPrivilegeEscalation(t *testing.T) {
	if _, err := capabilitiesFromProto(&pb.ApiKeyPermissions{}); err == nil {
		t.Fatal("explicit unset policy granted All")
	}
	ctx := contextkeys.WithAPIKeySurfaces(context.Background(), []string{apikey.RestrictedPolicy})
	_, err := (&Server{}).UpdateApiKey(ctx, connect.NewRequest(&pb.UpdateApiKeyRequest{Id: "key"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("update: %v", err)
	}
	_, err = (&Server{}).CreateApiKey(ctx, connect.NewRequest(&pb.CreateApiKeyRequest{Name: "escalation"}))
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("create: %v", err)
	}
}
