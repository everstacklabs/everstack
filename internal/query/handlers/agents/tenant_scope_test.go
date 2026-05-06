package agents

import (
	"context"
	"testing"
)

// These tests pin the post-2026-05-06 P0 contract for the agents query
// layer: every list-style handler must filter by tenant_id, and an
// empty tenant must short-circuit to an empty result rather than
// running an unscoped SQL query that returns every tenant's rows.
//
// We pass a nil *sqlx.DB on the handler. That guarantees that the
// short-circuit fires — any code path reaching SQL would panic.
// Asserting an empty, non-error return is therefore equivalent to
// proving the early return runs.

func TestListAgentsQueryHandler_EmptyTenantShortCircuits(t *testing.T) {
	h := &ListAgentsQueryHandler{db: nil}
	res, err := h.Handle(context.Background(), &ListAgentsQuery{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := res.([]AgentDefinitionReadModel)
	if !ok {
		t.Fatalf("expected []AgentDefinitionReadModel, got %T", res)
	}
	if len(out) != 0 {
		t.Fatalf("expected empty result, got %d agents", len(out))
	}
}

func TestListSessionsQueryHandler_EmptyTenantShortCircuits(t *testing.T) {
	h := &ListSessionsQueryHandler{db: nil}
	res, err := h.Handle(context.Background(), &ListSessionsQuery{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := res.([]AgentSessionReadModel)
	if !ok {
		t.Fatalf("expected []AgentSessionReadModel, got %T", res)
	}
	if len(out) != 0 {
		t.Fatalf("expected empty result, got %d sessions", len(out))
	}
}

func TestListApprovalReviewsQueryHandler_EmptyTenantShortCircuits(t *testing.T) {
	h := &ListApprovalReviewsQueryHandler{db: nil}
	res, err := h.Handle(context.Background(), &ListApprovalReviewsQuery{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, ok := res.(*ApprovalReviewsResult)
	if !ok {
		t.Fatalf("expected *ApprovalReviewsResult, got %T", res)
	}
	if out.Total != 0 || len(out.Reviews) != 0 {
		t.Fatalf("expected empty result, got total=%d reviews=%d", out.Total, len(out.Reviews))
	}
}
