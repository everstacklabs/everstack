package v1

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/api/common"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
)

// A banned user's key, or a suspended organisation's, does not resolve a
// CLI context.
func TestCLIRefusesKeysOfBannedUsersAndSuspendedOrgs(t *testing.T) {
	tenantlive.SetModerationCheck(func(tenantID, keyID, userID string) bool {
		return userID == "user-banned" || tenantID == "org-suspended"
	})
	t.Cleanup(func() { tenantlive.SetModerationCheck(nil) })

	for _, tc := range []struct {
		user, org string
		refused   bool
	}{
		{"user-banned", "org-live", true},
		{"user-ok", "org-suspended", true},
		{"user-ok", "org-live", false},
	} {
		raw, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		server := &CLIServer{db: sqlx.NewDb(raw, "sqlmock")}
		header := http.Header{}
		header.Set(common.EverstackApiKey, "sk-test")
		ctx := contextkeys.WithAPIKeyHashSecret(context.Background(), "test-secret")
		mock.ExpectQuery(`FROM api_keys WHERE hash = \$1`).
			WillReturnRows(sqlmock.NewRows([]string{"user_id", "org_id"}).AddRow(tc.user, tc.org))
		got, err := server.resolveAPIKeyContext(ctx, header)
		if tc.refused && connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Fatalf("%s/%s: err = %v, want Unauthenticated", tc.user, tc.org, err)
		}
		if !tc.refused && (err != nil || got.UserID != tc.user) {
			t.Fatalf("%s/%s: %+v, %v", tc.user, tc.org, got, err)
		}
		raw.Close()
	}
}
