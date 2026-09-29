package v1

import (
	"errors"
	"fmt"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestAgentSaveErrorMapsNameConflict(t *testing.T) {
	t.Parallel()

	pgErr := &pgconn.PgError{Code: "23505", ConstraintName: agentNameConstraint}
	tests := []struct {
		name string
		err  error
		want connect.Code
	}{
		{name: "pg error", err: fmt.Errorf("project agent: %w", pgErr), want: connect.CodeAlreadyExists},
		{name: "flattened through the bus", err: errors.New(`duplicate key value violates unique constraint "uq_agent_definitions_tenant_name"`), want: connect.CodeAlreadyExists},
		{name: "other unique constraint", err: &pgconn.PgError{Code: "23505", ConstraintName: "agent_definitions_pkey"}, want: connect.CodeInternal},
		{name: "other error", err: errors.New("connection refused"), want: connect.CodeInternal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := connect.CodeOf(agentSaveError(tt.err, "research-bot"))
			if got != tt.want {
				t.Fatalf("code = %v, want %v", got, tt.want)
			}
		})
	}
}
