package v1

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox/apps"
	"github.com/stretchr/testify/require"
)

func TestPushConsentBody(t *testing.T) {
	const review = `{"enabled":true,"expected_revision":2,"placement_id":"environment-app",
 "expected_active_release_id":"release","settings_digest":"digest","installation_id":"901",
 "repository_id":"9007199254740993","branch":"Team/Prod","port":3000,"other_port":3001,"confirm_production":true}`
	for _, body := range []string{review, `{"enabled":false,"expected_revision":0}`} {
		var want apps.PushChange
		require.NoError(t, json.Unmarshal([]byte(body), &want))
		got, ok := decodePushChange(strings.NewReader(body))
		require.True(t, ok)
		require.Equal(t, want, got)
	}
	for _, extra := range []string{`"enabled":false`, `"\u0065nabled":false`, `"Enabled":false`,
		`"confirm_production":false`, `"expected_revision":null`, `"tenant_id":"other"`, `"push":{}`,
	} {
		_, ok := decodePushChange(strings.NewReader(strings.TrimSuffix(review, "}") + "," + extra + "}"))
		require.False(t, ok, extra)
	}
}
