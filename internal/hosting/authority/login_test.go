package authority

import (
	"net/http"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/stretchr/testify/require"
)

func TestHumanHeaders(t *testing.T) {
	ctx := contextkeys.WithTenantAuthenticated(contextkeys.WithUserID(contextkeys.WithTenantID(t.Context(), "one"), "user"))
	h := http.Header{}
	require.True(t, HumanHeaders(ctx, h, "one"))
	for _, key := range []string{common.EverstackApiKey, common.LegacyMFApiKey, common.LegacyEverstackApiKey, "X-API-Key"} {
		h.Set(key, "")
		require.False(t, HumanHeaders(ctx, h, "one"))
		h.Del(key)
	}
	h.Set("Authorization", "Bearer test")
	require.False(t, HumanHeaders(ctx, h, "one"))
	cli := deviceauth.WithVerifiedLogin(ctx, deviceauth.Login{
		UserID: "user", InstanceID: "one", OrganizationID: "org",
		IssuedAt: time.Now().Add(-time.Minute), ExpiresAt: time.Now().Add(time.Minute),
	})
	require.True(t, HumanHeaders(cli, h, "one"))
	require.False(t, HumanHeaders(cli, h, "two"))
	require.False(t, HumanHeaders(contextkeys.WithUserID(cli, "other"), h, "one"))
	h.Add("Authorization", "")
	require.False(t, HumanHeaders(cli, h, "one"))
}
