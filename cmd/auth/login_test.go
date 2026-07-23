package auth

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
)

func TestBuildDeviceVerificationURLAddsUserCode(t *testing.T) {
	got, err := buildDeviceVerificationURL("https://everstack.example/device?source=cli", "ABCD-EFGH")
	if err != nil {
		t.Fatalf("buildDeviceVerificationURL() error = %v", err)
	}
	const want = "https://everstack.example/device?code=ABCD-EFGH&source=cli"
	if got != want {
		t.Fatalf("buildDeviceVerificationURL() = %q, want %q", got, want)
	}
}

func TestDeviceAuthSlowDownIncreasesPollInterval(t *testing.T) {
	t.Parallel()

	if got := nextDevicePollInterval(5*time.Second, "slow_down"); got != 10*time.Second {
		t.Fatalf("nextDevicePollInterval(slow_down) = %s, want 10s", got)
	}
	if got := nextDevicePollInterval(10*time.Second, "authorization_pending"); got != 10*time.Second {
		t.Fatalf("nextDevicePollInterval(pending) = %s, want unchanged", got)
	}
}

func TestResolveDeviceVerificationURIUsesAPIURLForRelativePath(t *testing.T) {
	got, err := resolveDeviceVerificationURI(
		"https://instance.example.com/",
		"/device",
	)
	if err != nil {
		t.Fatalf("resolveDeviceVerificationURI() error = %v", err)
	}
	if got != "https://instance.example.com/device" {
		t.Fatalf("resolveDeviceVerificationURI() = %q", got)
	}
}

func TestDeviceAuthPendingStatusCompatibility(t *testing.T) {
	for _, status := range []string{"authorization_pending", "pending", "slow_down"} {
		if !isDeviceAuthPendingStatus(status) {
			t.Errorf("isDeviceAuthPendingStatus(%q) = false, want true", status)
		}
	}
	for _, status := range []string{"authorized", "denied", "expired", ""} {
		if isDeviceAuthPendingStatus(status) {
			t.Errorf("isDeviceAuthPendingStatus(%q) = true, want false", status)
		}
	}
}

func TestSaveLoginContextPersistsEndpointAndOrganization(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg := &clicfg.Config{
		ActiveContext: "default",
		Contexts: map[string]clicfg.Context{
			"default": {Workspace: "workspace-a"},
		},
	}

	if err := saveLoginContext(cfg, "https://instance.example.com/", "org-a"); err != nil {
		t.Fatalf("saveLoginContext() error = %v", err)
	}

	active := cfg.ActiveCtx()
	if active.APIURL != "https://instance.example.com" {
		t.Fatalf("APIURL = %q, want instance endpoint", active.APIURL)
	}
	if active.OrgSlug != "org-a" {
		t.Fatalf("OrgSlug = %q, want org-a", active.OrgSlug)
	}
	if active.Workspace != "workspace-a" {
		t.Fatalf("Workspace = %q, want existing value preserved", active.Workspace)
	}

	path, err := clicfg.Path()
	if err != nil {
		t.Fatalf("config path: %v", err)
	}
	if _, err := os.Stat(filepath.Clean(path)); err != nil {
		t.Fatalf("saved config: %v", err)
	}
}

func TestBrowserAuthAvailableCanBeDisabledForHeadlessLogin(t *testing.T) {
	t.Setenv("EVS_NO_BROWSER", "true")
	if browserAuthAvailable() {
		t.Fatal("browserAuthAvailable() = true with EVS_NO_BROWSER=true")
	}
}
