package selfhosted

import (
	"context"
	"regexp"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
)

// ListTeamMembers accepted any valid session and read
// everstack.organization_members and everstack.invitations with no
// organization filter. The managed gateway runs this builtin handler against
// a database shared by every tenant, so a member of org A listed every
// org's members and invitees. The listing must be scoped to the caller's
// own organization in SQL.
func TestListTeamMembersIsScopedToCallersOrganization(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	server, err := CreateServer(sqlx.NewDb(db, "sqlmock"), &Config{
		SessionSecret:     "session-secret-at-least-32-bytes-long!!",
		SessionCookieName: "everstack_session",
		SessionMaxAge:     3600,
		ExternalURL:       "http://localhost:8089",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}

	callerID := uuid.New()
	orgA := uuid.New()
	now := time.Now().UTC()

	// Session -> user -> the caller's memberships (org A only).
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM everstack.sessions WHERE token = $1")).
		WithArgs("tok").
		WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "created_at"}).
			AddRow(uuid.New(), callerID, "tok", now.Add(time.Hour), now))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM everstack.users WHERE id = $1")).
		WithArgs(callerID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "created_at", "updated_at"}).
			AddRow(callerID, "a@example.com", now, now))
	mock.ExpectQuery(regexp.QuoteMeta("WHERE m.user_id = $1")).
		WithArgs(callerID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "role"}).
			AddRow(orgA, "org-a", "Org A", "owner"))

	// The listing itself: org A's members and invitations only.
	mock.ExpectQuery(regexp.QuoteMeta("FROM everstack.organization_members\n\t\tWHERE organization_id = $1")).
		WithArgs(orgA).
		WillReturnRows(sqlmock.NewRows([]string{"user_id", "role", "created_at"}).
			AddRow(callerID, "owner", now))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT * FROM everstack.users WHERE id = $1")).
		WithArgs(callerID).
		WillReturnRows(sqlmock.NewRows([]string{"id", "email", "created_at", "updated_at"}).
			AddRow(callerID, "a@example.com", now, now))

	req := connect.NewRequest(&authv1.ListTeamMembersRequest{})
	req.Header().Set("Cookie", "everstack_session=tok")
	resp, err := server.handler.ListTeamMembers(context.Background(), req)
	if err != nil {
		t.Fatalf("ListTeamMembers: %v", err)
	}
	if got := len(resp.Msg.GetMembers()); got != 1 {
		t.Fatalf("members = %d, want 1 (the caller's org only)", got)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("team listing must be filtered by the caller's organization: %v", err)
	}
}
