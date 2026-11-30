package deployment

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/gorilla/mux"
)

type rotatingStore struct{ Store }

func (*rotatingStore) GetKeyByHash(_ context.Context, _ string, candidates ...apikeylib.HashCandidate) (*DeploymentKey, error) {
	old, _ := apikeylib.HashWithSecret("evs_dk_rotation_test", "legacy-test")
	if len(candidates) != 2 || candidates[1].Hash != old || candidates[1].Version != 0 {
		return nil, errors.New("missing reader")
	}
	return &DeploymentKey{ID: "key", TenantID: "tenant", DeploymentID: "deployment"}, nil
}
func (*rotatingStore) GetDeployment(context.Context, string, string) (*Deployment, error) {
	return &Deployment{ID: "deployment", AgentID: "agent", TenantID: "tenant"}, nil
}
func (*rotatingStore) TouchKeyLastUsed(context.Context, string) error { return nil }
func TestDeploymentHandlerHashRotation(t *testing.T) {
	if os.Getenv("EVS_HASH_ROTATION_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDeploymentHandlerHashRotation$", "-test.count=1")
		cmd.Env = append(os.Environ(), "EVS_HASH_ROTATION_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("rotation subprocess failed: %s", out)
		}
		return
	}
	t.Setenv("EVS_API_KEY_HASH_SECRET", strings.Repeat("n", 40))
	t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", "1")
	t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", `{"0":"legacy-test"}`)
	h := NewHandler(&rotatingStore{}, nil)
	for _, agent := range []string{"agent", "other-agent"} {
		r := httptest.NewRequest("POST", "/", nil)
		r.Header.Set("Authorization", "Bearer evs_dk_rotation_test")
		r = mux.SetURLVars(r, map[string]string{"agent_id": agent})
		dep, key, ok := h.authenticate(httptest.NewRecorder(), r)
		if agent == "agent" {
			if !ok || dep.TenantID != "tenant" || key != "key" {
				t.Fatal("rotated deployment key rejected")
			}
		} else if ok {
			t.Fatal("rotated deployment key escaped agent scope")
		}
	}
}
