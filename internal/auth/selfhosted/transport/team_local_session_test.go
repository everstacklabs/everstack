package transport

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/google/uuid"
)

func callTeamMethod(env *exchangeTestEnv, ctx context.Context, method, token string) error {
	switch method {
	case "InviteTeamMember":
		req := connect.NewRequest(&authv1.InviteTeamMemberRequest{Email: "invite@example.test", Role: authv1.OrganizationRole_ORGANIZATION_ROLE_ADMIN})
		req.Header().Set("Cookie", "everstack_session="+token)
		_, err := env.handler.InviteTeamMember(ctx, req)
		return err
	case "ListTeamMembers":
		req := connect.NewRequest(&authv1.ListTeamMembersRequest{})
		req.Header().Set("Cookie", "everstack_session="+token)
		_, err := env.handler.ListTeamMembers(ctx, req)
		return err
	case "RemoveTeamMember":
		req := connect.NewRequest(&authv1.RemoveTeamMemberRequest{UserId: uuid.NewString()})
		req.Header().Set("Cookie", "everstack_session="+token)
		_, err := env.handler.RemoveTeamMember(ctx, req)
		return err
	case "RevokeInvitation":
		req := connect.NewRequest(&authv1.RevokeInvitationRequest{InvitationId: uuid.NewString()})
		req.Header().Set("Cookie", "everstack_session="+token)
		_, err := env.handler.RevokeInvitation(ctx, req)
		return err
	default:
		env.t.Fatalf("unknown method %s", method)
		return nil
	}
}

func TestTeamMethodsRejectInvalidLocalCookieWithCloudRelay(t *testing.T) {
	for _, mode := range []string{"off", "shadow"} {
		for _, method := range []string{"InviteTeamMember", "ListTeamMembers", "RemoveTeamMember", "RevokeInvitation"} {
			t.Run(mode+"/"+method, func(t *testing.T) {
				t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
				env := newExchangeTestEnv(t, true)
				env.mock.ExpectQuery(`SELECT \* FROM everstack\.sessions WHERE token = \$1`).WithArgs("junk").WillReturnRows(sqlmock.NewRows([]string{"id"}))
				err := callTeamMethod(env, managedSessionContext(uuid.New(), exchangeOrgA, "acme", "admin"), method, "junk")
				if connect.CodeOf(err) != connect.CodeUnauthenticated || err.Error() != "unauthenticated: invalid session" {
					t.Errorf("expected master's invalid-session response, got %v", err)
				}
				seen := env.statements()
				if len(seen) != 1 || !strings.Contains(seen[0], "sessions WHERE token") {
					t.Errorf("invalid cookie reached downstream SQL: %q", seen)
				}
			})
		}
	}
}

func TestTeamInviteUsesLocalMembershipRole(t *testing.T) {
	for _, mode := range []string{"off", "shadow"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", mode)
			env := newExchangeTestEnv(t, true)
			user := uuid.New()
			now := time.Now()
			env.mock.ExpectQuery(`SELECT \* FROM everstack\.sessions WHERE token = \$1`).WithArgs("local-cookie").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "created_at"}).AddRow(uuid.New(), user, "local-cookie", now.Add(time.Hour), now))
			env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE id = \$1`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id"}).AddRow(user, "cloud-subject"))
			env.mock.ExpectQuery(`SELECT o\.id, o\.slug, o\.name, m\.role`).WithArgs(user).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "role"}).AddRow(exchangeOrgA, "acme", "Acme", "member"))
			err := callTeamMethod(env, managedSessionContext(user, exchangeOrgA, "acme", "admin"), "InviteTeamMember", "local-cookie")
			if connect.CodeOf(err) != connect.CodePermissionDenied || err.Error() != "permission_denied: insufficient permissions to invite with this role" {
				t.Errorf("local member with platform admin must fail master's invite role gate, got %v", err)
			}
			seen := env.statements()
			if len(seen) != 3 {
				t.Errorf("role-denied invitation reached downstream SQL: %q", seen)
			}
		})
	}
}
