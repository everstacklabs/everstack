package api_key

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
)

func TestCreateKeyUsesActiveHashVersion(t *testing.T) {
	if os.Getenv("EVS_HASH_ROTATION_CHILD") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestCreateKeyUsesActiveHashVersion$", "-test.count=1")
		cmd.Env = append(os.Environ(), "EVS_HASH_ROTATION_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("rotation subprocess failed: %s", out)
		}
		return
	}
	secret := strings.Repeat("n", 40)
	t.Setenv("EVS_API_KEY_HASH_SECRET", secret)
	t.Setenv("EVS_API_KEY_HASH_WRITE_VERSION", "1")
	t.Setenv("EVS_API_KEY_HASH_READ_SECRETS", `{"0":"legacy-test"}`)
	for _, surfaces := range [][]string{nil, {"mcp"}} {
		cmd := NewCreateApiKeyCommand("test", "API_KEY_TYPE_ORG", "evs_sk_rotation_test", "creator", "organization", "")
		cmd.Surfaces = surfaces
		events, err := NewApiKeyCommandHandler().Handle(context.Background(), cmd)
		if err != nil || len(events) != 1 {
			t.Fatal(err)
		}
		var payload struct {
			Hash    string `json:"hash"`
			Version int64  `json:"hash_version"`
		}
		if err := json.Unmarshal(events[0].Payload, &payload); err != nil {
			t.Fatal(err)
		}
		hash, _ := apikeylib.HashWithSecret(cmd.Plaintext, secret)
		if payload.Version != 1 || payload.Hash != apikeylib.StoredHash(hash, surfaces) {
			t.Fatal("new key event did not use current version")
		}
	}
}
