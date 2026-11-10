package contextkeys

import (
	"context"
	"testing"
)

func TestMayUseDashboard(t *testing.T) {
	keyed := WithAPIKeyID(context.Background(), "key-1")
	limited := WithAPIKeySurfaces(context.Background(), []string{"mcp"})
	userWithKey := WithAPIKeyID(user, "key-1")
	for _, tc := range []struct {
		name string
		ctx  context.Context
		open bool
		want bool
	}{
		{"verified user", user, false, true},
		{"anonymous, login required", context.Background(), false, false},
		{"anonymous, open dashboard", context.Background(), true, true},
		{"api key, login required", keyed, false, false},
		{"api key, open dashboard", keyed, true, false},
		{"limited key, open dashboard", limited, true, false},
		{"user presenting a key", userWithKey, false, false},
	} {
		if got := MayUseDashboard(tc.ctx, tc.open); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
