package transport

import (
	"context"
	"os"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/auth/selfhosted/domain"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/repository"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/service"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
)

// A session whose user belongs to no organization (a member removed while a
// session survived) must not resolve to a signed-in user, and resolving it
// must never create a membership. GetSession used to make such a user the
// owner of the instance's organization. Real Postgres; requires
// EVS_SESSION_TEST_DSN.
func TestOrglessSessionIsNotSignedInAndGainsNoMembership(t *testing.T) {
	e := sessionlivetest.NewCE(t)
	ddl, err := os.ReadFile("../../../database/migrations/sql/postgres/organizations_billing_columns_20260501234812/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(t, `SET search_path TO everstack; `+string(ddl))
	ctx := context.Background()

	e.Exec(t, `UPDATE everstack.users SET external_id = 'local:' || id::text WHERE id = $1`, e.UserID)

	// The instance has an organization with an owner; e.UserID is not in it.
	orgID, ownerID := uuid.New(), uuid.New()
	e.Exec(t, `INSERT INTO everstack.users (id, external_id, email) VALUES ($1, $2, 'owner@example.test')`, ownerID, "local:"+ownerID.String())
	e.Exec(t, `INSERT INTO everstack.organizations (id, slug, name) VALUES ($1, 'default', 'Default Organization')`, orgID)
	e.Exec(t, `INSERT INTO everstack.organization_members (organization_id, user_id, role) VALUES ($1, $2, 'owner')`, orgID, ownerID)
	e.Exec(t, `INSERT INTO everstack.sessions (user_id, token, expires_at) VALUES ($1, 'orphan-token', $2)`, e.UserID, time.Now().Add(time.Hour))

	cfg := &domain.InternalConfig{Session: domain.SessionConfig{CookieName: "everstack_session", MaxAge: time.Hour}}
	svc := service.NewSelfHostedAuthService(cfg,
		repository.NewUserRepository(e.DB),
		repository.NewSessionRepository(e.DB),
		repository.NewCredentialsRepository(e.DB),
		repository.NewInvitationRepository(e.DB),
		repository.NewMagicLinkRepository(e.DB),
		repository.NewOrganizationRepository(e.DB),
		nil,
	)
	h := NewSelfHostedAuthHandler(cfg, svc, 0, nil)

	req := connect.NewRequest(&authv1.GetSessionRequest{})
	req.Header().Set("Cookie", "everstack_session=orphan-token")
	resp, err := h.GetSession(ctx, req)
	if err != nil {
		t.Fatalf("GetSession: %v", err)
	}
	if resp.Msg.GetAuthenticated() {
		t.Errorf("GetSession authenticated an organization-less session as %+v", resp.Msg.GetUser())
	}
	var n int
	if err := e.DB.Get(&n, `SELECT COUNT(*) FROM everstack.organization_members WHERE user_id = $1`, e.UserID); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("resolving the session created %d membership(s)", n)
	}
}
