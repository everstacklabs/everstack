package v1

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"testing"

	"connectrpc.com/connect"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/pgscratch"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// The handler scopes the settings write to the caller's tenant on its own,
// without relying on the ownership interceptor (not installed here): another
// tenant gets NotFound and the row is unchanged, the owner's write lands.
func TestPGUpdateSandboxAutoIntervalsIsTenantScoped(t *testing.T) {
	db := pgscratch.New(t, "auto_intervals_rpc")
	ddl, err := os.ReadFile("../../../../orchestrator/sandbox/testdata/sandbox_instances.sql")
	if err != nil {
		t.Fatal(err)
	}
	pgscratch.MustExec(t, db, string(ddl),
		`INSERT INTO sandbox_instances (id, tenant_id, session_id, backend, image, persistent)
		 VALUES ('sbx_owned', 'tenant-a', 'sbx_owned', 'docker', 'img', true)`)
	s := &Server{lifecycleRepo: sandboxlc.NewRepository(db)}

	update := func(tenantID string, mins int32) error {
		ctx := contextkeys.WithTenantID(context.Background(), tenantID)
		_, err := s.UpdateSandboxAutoIntervals(ctx, connect.NewRequest(&agentspb.UpdateSandboxAutoIntervalsRequest{
			SandboxId: "sbx_owned", AutoStopInterval: &mins,
		}))
		return err
	}
	stored := func() sql.NullInt64 {
		var v sql.NullInt64
		if err := db.Get(&v, "SELECT auto_stop_minutes FROM sandbox_instances WHERE id = 'sbx_owned'"); err != nil {
			t.Fatal(err)
		}
		return v
	}

	err = update("tenant-b", 60)
	var cerr *connect.Error
	if !errors.As(err, &cerr) || cerr.Code() != connect.CodeNotFound {
		t.Fatalf("foreign tenant: err = %v, want NotFound", err)
	}
	if got := stored(); got.Valid {
		t.Fatalf("foreign tenant changed auto_stop_minutes to %v", got)
	}

	if err := update("tenant-a", 60); err != nil {
		t.Fatalf("owner: %v", err)
	}
	if got := stored(); !got.Valid || got.Int64 != 60 {
		t.Fatalf("auto_stop_minutes = %v, want 60", got)
	}
}
