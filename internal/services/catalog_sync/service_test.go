package catalog_sync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
)

func TestAppliedCatalogSyncDoesNotRemainPending(t *testing.T) {
	t.Parallel()

	sourceDir := t.TempDir()
	writeTestCatalogFile(t, sourceDir, "version.txt", "2.4.0\n")
	writeTestCatalogFile(t, sourceDir, "models.yaml", `
providers:
  example:
    name: Example
    models:
      - name: example-model
        display_name: Example Model
`)
	writeTestCatalogFile(t, sourceDir, "providers.yaml", `
providers:
  example:
    display_name: Example
`)
	writeTestCatalogFile(t, sourceDir, "changelog.yaml", "versions: []\n")
	cacheDir := t.TempDir()

	config := &Config{
		Source:       "local",
		LocalPath:    sourceDir,
		CacheDir:     cacheDir,
		SyncInterval: time.Hour,
	}
	embeddedModels := &validator.ModelsConfig{Providers: map[string]validator.ProviderConfig{}}
	embeddedProviders := map[string]interface{}{"providers": map[string]interface{}{}}
	service := NewService(
		config,
		embeddedModels,
		embeddedProviders,
	)

	if err := service.syncCatalog(context.Background(), false); err != nil {
		t.Fatalf("syncCatalog() error = %v", err)
	}

	_, _, hasUpdates, newModels, newProviders, _ := service.GetStatus()
	if hasUpdates {
		t.Fatal("hasUpdates = true after the catalog was successfully applied")
	}
	if newModels != 1 || newProviders != 1 {
		t.Fatalf("change counts = (%d models, %d providers), want (1, 1)", newModels, newProviders)
	}

	if err := service.syncCatalog(context.Background(), true); err != nil {
		t.Fatalf("forced syncCatalog() error = %v", err)
	}
	_, _, _, newModels, newProviders, _ = service.GetStatus()
	if newModels != 0 || newProviders != 0 {
		t.Fatalf("reapplied catalog change counts = (%d models, %d providers), want (0, 0)", newModels, newProviders)
	}

	restored := NewService(
		config,
		&validator.ModelsConfig{Providers: map[string]validator.ProviderConfig{}},
		map[string]interface{}{"providers": map[string]interface{}{}},
	)
	providers := restored.GetCachedProviders()
	providerMap, ok := providers["providers"].(map[string]interface{})
	if !ok || providerMap["example"] == nil {
		t.Fatalf("restored providers = %#v, want cached example provider", providers)
	}
}

func TestStartDoesNotPutRemoteCatalogOnReadinessPath(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		http.Error(response, "unavailable", http.StatusServiceUnavailable)
	}))
	t.Cleanup(server.Close)
	t.Setenv("EVS_CATALOG_PUBLIC_KEY", "")
	t.Setenv("EVS_CATALOG_PUBLIC_KEYS", "")
	t.Setenv("EVS_CATALOG_REQUIRE_SIGNATURE", "false")

	service := NewService(&Config{
		Source:         "remote",
		RemoteURL:      server.URL,
		EnableAutoSync: true,
		SyncInterval:   time.Hour,
		CacheDir:       t.TempDir(),
		Timeout:        time.Second,
	}, &validator.ModelsConfig{Providers: map[string]validator.ProviderConfig{}}, map[string]interface{}{
		"providers": map[string]interface{}{},
	})
	ctx, cancel := context.WithCancel(context.Background())
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	time.Sleep(20 * time.Millisecond)
	if got := requests.Load(); got != 0 {
		t.Fatalf("remote catalog requests during service startup = %d, want 0", got)
	}
}

func TestAutomaticSyncRejectsOlderCatalogVersion(t *testing.T) {
	sourceDir := t.TempDir()
	writeTestCatalogFile(t, sourceDir, "version.txt", "2.4.0\n")
	writeTestCatalogFile(t, sourceDir, "models.yaml", `
providers:
  example:
    name: Example
    models:
      - name: replayed-model
        display_name: Replayed Model
`)
	writeTestCatalogFile(t, sourceDir, "providers.yaml", `
providers:
  example:
    display_name: Example
`)
	writeTestCatalogFile(t, sourceDir, "changelog.yaml", "versions: []\n")
	cacheDir := t.TempDir()
	cache := NewCache(cacheDir)
	if err := cache.SaveCatalog(&CatalogFiles{
		Version: "2.5.0",
		Models: []byte(`
providers:
  example:
    name: Example
    models:
      - name: current-model
        display_name: Current Model
`),
		Providers: []byte(`
providers:
  example:
    display_name: Example
`),
		Changelog: []byte("versions: []\n"),
	}); err != nil {
		t.Fatal(err)
	}

	service := NewService(&Config{
		Source:       "local",
		LocalPath:    sourceDir,
		CacheDir:     cacheDir,
		SyncInterval: time.Hour,
	}, &validator.ModelsConfig{Providers: map[string]validator.ProviderConfig{}}, map[string]interface{}{
		"providers": map[string]interface{}{},
	})
	if err := service.syncCatalog(context.Background(), false); err != nil {
		t.Fatalf("syncCatalog() error = %v", err)
	}

	version, _, _, _, _, _ := service.GetStatus()
	if version != "2.5.0" {
		t.Fatalf("current version = %q, want 2.5.0", version)
	}
	files, err := cache.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if files.Version != "2.5.0" || !strings.Contains(string(files.Models), "current-model") {
		t.Fatalf("cached catalog was downgraded: %#v", files)
	}
}

func TestForcedSyncRejectsOlderCatalogVersion(t *testing.T) {
	sourceDir := t.TempDir()
	writeTestCatalogFile(t, sourceDir, "version.txt", "2.4.0\n")
	writeTestCatalogFile(t, sourceDir, "models.yaml", `
providers:
  example:
    name: Example
    models:
      - name: replayed-model
        display_name: Replayed Model
`)
	writeTestCatalogFile(t, sourceDir, "providers.yaml", `
providers:
  example:
    display_name: Example
`)
	writeTestCatalogFile(t, sourceDir, "changelog.yaml", "versions: []\n")
	cacheDir := t.TempDir()
	cache := NewCache(cacheDir)
	if err := cache.SaveCatalog(&CatalogFiles{
		Version: "2.5.0",
		Models: []byte(`
providers:
  example:
    name: Example
    models:
      - name: current-model
        display_name: Current Model
`),
		Providers: []byte(`
providers:
  example:
    display_name: Example
`),
	}); err != nil {
		t.Fatal(err)
	}

	service := NewService(&Config{
		Source:       "local",
		LocalPath:    sourceDir,
		CacheDir:     cacheDir,
		SyncInterval: time.Hour,
	}, &validator.ModelsConfig{Providers: map[string]validator.ProviderConfig{}}, map[string]interface{}{
		"providers": map[string]interface{}{},
	})
	err := service.syncCatalog(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "refusing to apply older") {
		t.Fatalf("forced syncCatalog() error = %v, want downgrade rejection", err)
	}
	files, loadErr := cache.LoadCatalog()
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if files.Version != "2.5.0" || !strings.Contains(string(files.Models), "current-model") {
		t.Fatalf("forced sync downgraded cached catalog: %#v", files)
	}
}

func writeTestCatalogFile(t *testing.T, dir, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
