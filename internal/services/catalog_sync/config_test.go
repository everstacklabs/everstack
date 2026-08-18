package catalog_sync

import (
	"testing"
	"time"
)

func TestDefaultConfigUsesRegisteredRemoteURLVariable(t *testing.T) {
	t.Setenv("EVS_CATALOG_REMOTE_URL", "https://catalog.example.test/stable")
	t.Setenv("EVS_CATALOG_URL", "https://legacy.example.test")

	if got := DefaultConfig().RemoteURL; got != "https://catalog.example.test/stable" {
		t.Fatalf("DefaultConfig().RemoteURL = %q", got)
	}
}

func TestDefaultConfigUsesRegisteredSyncVariables(t *testing.T) {
	t.Setenv("EVS_CATALOG_ENABLE_AUTO_SYNC", "false")
	t.Setenv("EVS_CATALOG_SYNC_ENABLED", "true")
	t.Setenv("EVS_CATALOG_SYNC_INTERVAL", "5m")

	config := DefaultConfig()
	if config.EnableAutoSync {
		t.Fatal("DefaultConfig().EnableAutoSync = true")
	}
	if config.SyncInterval != 5*time.Minute {
		t.Fatalf("DefaultConfig().SyncInterval = %s", config.SyncInterval)
	}
}

func TestDefaultConfigKeepsLegacyRemoteURLAlias(t *testing.T) {
	t.Setenv("EVS_CATALOG_REMOTE_URL", "")
	t.Setenv("EVS_CATALOG_URL", "https://legacy.example.test")

	if got := DefaultConfig().RemoteURL; got != "https://legacy.example.test" {
		t.Fatalf("DefaultConfig().RemoteURL = %q", got)
	}
}
