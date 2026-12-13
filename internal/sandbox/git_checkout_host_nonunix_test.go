//go:build !unix

package sandbox

import (
	"context"
	"errors"
	"testing"
)

func TestHostGitCheckoutUnsupportedPlatform(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	cmd := hostGitCheckoutCommand(ctx, dir, "", "", "", 64, "", true)
	if _, err := runHostGitCheckout(ctx, cancel, cmd, 64); !errors.Is(err, ErrHostGitCheckoutUnsupported) {
		t.Fatalf("unsupported host checkout: %v", err)
	}
}
