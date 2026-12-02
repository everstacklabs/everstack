package runtime

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestExpireApprovalReviewIsTenantScopedAndRemovesGate(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	sqlxDB := sqlx.NewDb(db, "sqlmock")
	manager := &SessionManager{
		db: sqlxDB,
		approvals: map[string]*approvalGate{
			"review-1": {
				sessionID:  "session-1",
				reviewID:   "review-1",
				decisionCh: make(chan ApprovalDecision, 1),
			},
		},
	}

	mock.ExpectExec(`UPDATE agent_approval_reviews`).
		WithArgs("review-1", "tenant-1").
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE agent_sessions`).
		WithArgs("session-1", "tenant-1").
		WillReturnResult(sqlmock.NewResult(0, 1))

	manager.expireApprovalReview(context.Background(), "review-1", "tenant-1", "session-1")

	manager.mu.RLock()
	_, exists := manager.approvals["review-1"]
	manager.mu.RUnlock()
	if exists {
		t.Fatal("timed-out review gate was not removed")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("database expectations: %v", err)
	}
}
