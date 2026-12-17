package authority

import (
	"context"
	"net/http"
	"strings"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/jmoiron/sqlx"
)

// HumanHeaders rejects mixed credentials even when an outer authenticator
// selected a cookie. A bearer needs the verified human device login as well.
// This is only a veto. A missing header never authenticates anyone.
func HumanHeaders(ctx context.Context, h http.Header, instance string) bool {
	for _, header := range []string{common.EverstackApiKey, common.LegacyMFApiKey, common.LegacyEverstackApiKey, "X-API-Key"} {
		if len(h.Values(header)) != 0 {
			return false
		}
	}
	if values := h.Values(common.Authorization); len(values) != 0 {
		token, bearer := strings.CutPrefix(values[0], "Bearer ")
		login, verified := deviceauth.VerifiedLogin(ctx, instance)
		return len(values) == 1 && bearer && strings.TrimSpace(token) != "" && !apikey.HasIssuedKeyPrefix(strings.TrimSpace(token)) &&
			verified && login.UserID == contextkeys.GetAuthenticatedUserID(ctx)
	}
	return true
}

// RecheckLogin binds a fresh membership check to the original cookie or
// device login. A different live session cannot renew an expired approval.
func RecheckLogin(ctx context.Context, db *sqlx.DB, d entryaccess.Decision) Verdict {
	if db == nil {
		return Retry
	}
	if login, ok := deviceauth.VerifiedLogin(ctx, d.InstanceID); ok {
		if login.UserID != d.UserID || login.OrganizationID != d.OrgID || login.UserID != d.PlatformUserID {
			return Revoke
		}
		revoked, err := deviceauth.CredentialsRevoked(ctx, db, login.UserID, login.IssuedAt)
		if err != nil {
			return Retry
		}
		if revoked {
			return Revoke
		}
		return Permit
	}
	if err := sessionlive.Recheck(ctx, db, d.UserID); err != nil {
		if sessionlive.IsRejected(err) {
			return Revoke
		}
		return Retry
	}
	return Permit
}
