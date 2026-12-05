package recovery

import (
	"context"
	"errors"
	"testing"
)

func TestOperationPostgresKeepsTerminalResultAfterChildDeletion(t *testing.T) {
	db := recoveryDB(t)
	r := NewRepository(db)
	ctx := context.Background()
	for _, state := range []string{"completed", "failed"} {
		_, err := db.Exec(`INSERT INTO sandbox_checkpoint_operations(id,tenant_id,instance_id,idempotency_key,request_sha256,kind,source_sandbox_id,source_incarnation,source_run_id,child_sandbox_id,state)
 VALUES($1,'tenant','instance',$1,repeat('a',64),'restore','parent','inc','run','deleted-child',$1)`, state)
		if err != nil {
			t.Fatal(err)
		}
		op, err := r.GetOperation(ctx, Scope{TenantID: "tenant", InstanceID: "instance"}, state)
		if err != nil || op.State != state {
			t.Fatalf("child lifecycle overwrote durable result: %+v %v", op, err)
		}
		if _, err := r.GetOperation(ctx, Scope{TenantID: "foreign", InstanceID: "instance"}, state); !errors.Is(err, ErrNotFound) {
			t.Fatalf("foreign tenant read operation: %v", err)
		}
		if _, err := r.GetOperation(ctx, Scope{TenantID: "tenant", InstanceID: "other-instance"}, state); !errors.Is(err, ErrNotFound) {
			t.Fatalf("foreign instance read operation: %v", err)
		}
	}
}
