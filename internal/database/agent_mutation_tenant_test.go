package database

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

const agentProjectionTenant = "11111111-1111-1111-1111-111111111111"

func TestAgentUpdatedProjectionScopesTheWriteToTheTenant(t *testing.T) {
	pm, mock := agentProjectionManager(t)
	mock.ExpectExec(regexp.QuoteMeta("UPDATE agent_definitions SET updated_at = $2::timestamptz WHERE id = $1 AND tenant_id = $3")).
		WithArgs("agent-1", "2026-11-16T12:00:00Z", agentProjectionTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))

	event := projectionUpdateEvent(t, "agent.updated", map[string]interface{}{
		"id":         "agent-1",
		"tenant_id":  agentProjectionTenant,
		"updated_at": "2026-11-16T12:00:00Z",
	})
	if err := pm.handleAgentUpdated(context.Background(), event); err != nil {
		t.Fatalf("projection error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAgentDeletedProjectionScopesAllWritesToTheTenant(t *testing.T) {
	pm, mock := agentProjectionManager(t)
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE agent_definitions
		SET deleted_at = $2::timestamptz, enabled = FALSE, updated_at = $2::timestamptz
		WHERE id = $1 AND tenant_id = $3 AND deleted_at IS NULL
	`)).
		WithArgs("agent-1", "2026-11-16T12:00:00Z", agentProjectionTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE sandbox_crons SET enabled = FALSE, updated_at = NOW()
		WHERE tenant_id = $2
		AND session_id IN (SELECT id FROM agent_sessions WHERE agent_id = $1 AND tenant_id = $2)
	`)).
		WithArgs("agent-1", agentProjectionTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`
		UPDATE sandbox_webhooks SET enabled = FALSE, updated_at = NOW()
		WHERE tenant_id = $2
		AND session_id IN (SELECT id FROM agent_sessions WHERE agent_id = $1 AND tenant_id = $2)
	`)).
		WithArgs("agent-1", agentProjectionTenant).
		WillReturnResult(sqlmock.NewResult(0, 1))

	event := projectionUpdateEvent(t, "agent.deleted", map[string]interface{}{
		"id":         "agent-1",
		"tenant_id":  agentProjectionTenant,
		"deleted_at": "2026-11-16T12:00:00Z",
	})
	if err := pm.handleAgentDeleted(context.Background(), event); err != nil {
		t.Fatalf("projection error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAgentWriteProjectionsRequireTenantIdentity(t *testing.T) {
	pm, _ := agentProjectionManager(t)
	for _, eventType := range []string{"agent.updated", "agent.deleted"} {
		t.Run(eventType, func(t *testing.T) {
			event := projectionUpdateEvent(t, eventType, map[string]interface{}{
				"id":         "agent-1",
				"updated_at": "2026-11-16T12:00:00Z",
				"deleted_at": "2026-11-16T12:00:00Z",
			})
			var err error
			if eventType == "agent.updated" {
				err = pm.handleAgentUpdated(context.Background(), event)
			} else {
				err = pm.handleAgentDeleted(context.Background(), event)
			}
			if err == nil {
				t.Fatal("projection error = nil, want missing tenant error")
			}
		})
	}
}
