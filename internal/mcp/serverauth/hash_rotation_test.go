package serverauth

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/query"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
)

type rotationLookup struct{ revoked bool }

func (s *rotationLookup) Handle(_ context.Context, q query.Query) (interface{}, error) {
	got := q.(*apikeyq.GetApiKeyByHashQuery)
	old, _ := apikeylib.HashWithSecret("evs_sk_rotation_test", "legacy-test")
	if s.revoked || len(got.Candidates) != 2 || got.Candidates[1].Hash != old || got.Candidates[1].Version != 0 {
		return nil, nil
	}
	return apikeyq.APIKeyReadModel{ID: "rotation-key", OrgID: strptr("rotation-tenant"), Surfaces: []string{"mcp"}}, nil
}
func TestMCPHashRotationCandidates(t *testing.T) {
	if os.Getenv("EVS_HASH_ROTATION_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMCPHashRotationCandidates$", "-test.count=1")
		cmd.Env = append(os.Environ(), "EVS_HASH_ROTATION_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("rotation subprocess failed: %s", out)
		}
		return
	}
	t.Setenv("EVS_API_KEY_HASH_SECRET", strings.Repeat("n", 40))
	t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", "1")
	t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", `{"0":"legacy-test"}`)
	store := &rotationLookup{}
	auth := newWithLookup(store, nil).ForSurface(apikeylib.SurfaceMCP)
	request := req(t, "Authorization", "Bearer evs_sk_rotation_test")
	if tenant, key, ok := auth.AuthenticateKey(request); !ok || tenant != "rotation-tenant" || key != "rotation-key" {
		t.Fatal("legacy MCP key rejected")
	}
	if _, _, ok := auth.ForSurface(apikeylib.SurfaceInference).AuthenticateKey(request); ok {
		t.Fatal("upgraded bot escaped MCP scope")
	}
	store.revoked = true
	if _, _, ok := auth.AuthenticateKey(request); ok {
		t.Fatal("revoked MCP key accepted")
	}
}
