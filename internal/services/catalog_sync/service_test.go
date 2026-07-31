package catalog_sync

import (
	"context"
	"os"
	"path/filepath"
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

func writeTestCatalogFile(t *testing.T, dir, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}
