package transport

import (
	"context"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/service"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Under enforce, a policy that could not be read is an outage. The auth
// handlers still refuse, but they say "unavailable": GetSession must not
// answer "not authenticated" (the console would sign the person out), and a
// sign-in must not be told the person has no organization.
func TestEntryOutageIsNotASignOut(t *testing.T) {
	for _, path := range []string{"get_session", "sign_in"} {
		t.Run(path, func(t *testing.T) {
			t.Setenv("EVS_ACCESS_ENTRY_MODE", "enforce")
			env := newExchangeTestEnv(t, true)
			raw, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			env.handler.SetEntryAuthorizationDB(sqlx.NewDb(raw, "sqlmock"))
			local := uuid.New()
			subject := uuid.NewString()
			now := time.Now()
			ctx := entryaccess.WithTarget(context.Background(), entryaccess.Target{OrganizationID: exchangeOrgA.String(), InstanceID: "configured-instance"})
			// The platform cannot be read.
			m.ExpectQuery("SELECT id::text FROM everstack.users").WithArgs(subject).WillReturnError(context.DeadlineExceeded)
			if path == "sign_in" {
				env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE external_id = \$1`).WithArgs(subject).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id", "email", "created_at", "updated_at"}).AddRow(local, subject, "test@example.test", now, now))
				env.mock.ExpectExec("UPDATE auth_config").WillReturnResult(sqlmock.NewResult(0, 0))
				user, err := env.handler.admitCloudSignIn(ctx, cloudSignIn{ExternalID: subject, Email: "test@example.test", OrgID: exchangeOrgA.String()})
				if user != nil || !errors.Is(err, errCloudSignInUnavailable) || errors.Is(err, service.ErrNoOrganization) {
					t.Fatalf("user=%v err=%v", user, err)
				}
			} else {
				env.mock.ExpectQuery(`SELECT \* FROM everstack\.sessions WHERE token = \$1`).WithArgs("local-cookie").WillReturnRows(sqlmock.NewRows([]string{"id", "user_id", "token", "expires_at", "created_at"}).AddRow(uuid.New(), local, "local-cookie", now.Add(time.Hour), now))
				env.mock.ExpectQuery(`SELECT \* FROM everstack\.users WHERE id = \$1`).WithArgs(local).WillReturnRows(sqlmock.NewRows([]string{"id", "external_id"}).AddRow(local, subject))
				env.mock.ExpectQuery(`SELECT o\.id, o\.slug, o\.name, m\.role`).WithArgs(local).WillReturnRows(sqlmock.NewRows([]string{"id", "slug", "name", "role"}).AddRow(exchangeOrgA, "acme", "Acme", "member"))
				req := connect.NewRequest(&authv1.GetSessionRequest{})
				req.Header().Set("Cookie", "everstack_session=local-cookie")
				resp, err := env.handler.GetSession(ctx, req)
				if resp != nil || connect.CodeOf(err) != connect.CodeUnavailable {
					t.Fatalf("resp=%v err=%v", resp, err)
				}
			}
			if err := m.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
