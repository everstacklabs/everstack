package serve

import (
	"context"
	"errors"
	"testing"

	"github.com/gorilla/mux"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/edition"
)

func TestManagedEditionError(t *testing.T) {
	tests := []struct {
		name    string
		managed bool
		current string
		want    error
	}{
		{name: "managed community edition is refused", managed: true, current: "ce", want: errManagedGatewayNeedsEnterprise},
		{name: "managed enterprise starts", managed: true, current: "ee", want: nil},
		{name: "managed dev build starts", managed: true, current: "dev", want: nil},
		{name: "standalone community edition starts", managed: false, current: "ce", want: nil},
		{name: "standalone enterprise starts", managed: false, current: "ee", want: nil},
	}
	for _, tt := range tests {
		if err := managedEditionError(tt.managed, tt.current); !errors.Is(err, tt.want) {
			t.Errorf("%s: managedEditionError(%v, %q) = %v, want %v", tt.name, tt.managed, tt.current, err, tt.want)
		}
	}
}

// TestStartAPIRefusesManagedCommunityEdition drives the real startup path:
// EVS_PLATFORM_DSN alone makes the gateway managed, and in a CE build that
// must stop startAPI before it opens anything. The check runs ahead of the
// API key hash checks, so this needs no secret and does not prime the
// process-wide secret cache for other tests.
func TestStartAPIRefusesManagedCommunityEdition(t *testing.T) {
	if edition.Current() != "ce" {
		t.Skipf("edition %q: the refusal only applies to the Community Edition build", edition.Current())
	}
	t.Setenv("EVS_PLATFORM_DSN", "postgres://unused.invalid/everstack")

	_, err := startAPI(context.Background(), &validator.Config{}, "", nil, mux.NewRouter(), &GatewayAPIRuntime{})
	if !errors.Is(err, errManagedGatewayNeedsEnterprise) {
		t.Fatalf("startAPI(managed, ce) error = %v, want %v", err, errManagedGatewayNeedsEnterprise)
	}
}
