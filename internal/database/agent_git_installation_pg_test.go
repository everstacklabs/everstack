package database

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
)

func TestPGAgentGitInstallationProjection(t *testing.T) {
	db := pgscratch.New(t, "agent_git_installation")
	migration, err := os.ReadFile("migrations/sql/postgres/agent_sandbox_git_installation_20261213002200/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, `CREATE TABLE agent_definitions (
  id text PRIMARY KEY, tenant_id text NOT NULL, updated_at timestamptz, deleted_at timestamptz);
  INSERT INTO agent_definitions (id,tenant_id) VALUES ('agent','tenant')`, string(migration))

	pm := NewProjectionManager(db, nil)
	payload := map[string]any{"id": "agent", "tenant_id": "tenant", "updated_at": time.Now().UTC()}
	for _, step := range []struct {
		field string
		want  int64
	}{
		{"9223372036854775807", 9223372036854775807},
		{"", 9223372036854775807},
		{"0", 0},
	} {
		if step.field != "" {
			payload["sandbox_git_installation_id"] = step.field
		} else {
			delete(payload, "sandbox_git_installation_id")
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		if err := pm.handleAgentUpdated(t.Context(), Event{Payload: raw}); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := db.Get(&id, `SELECT sandbox_git_installation_id FROM agent_definitions WHERE id='agent'`); err != nil || id != step.want {
			t.Fatalf("projected id %d, want %d, error %v", id, step.want, err)
		}
	}
}
