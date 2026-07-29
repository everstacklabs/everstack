package validator

import "testing"

func TestBuildLegacyModelsProviderPreservesReleaseDate(t *testing.T) {
	t.Parallel()

	provider := &CatalogProviderConfig{
		DisplayName: "Example",
		BaseURL:     "https://example.com/v1",
	}
	models := []CatalogModelConfig{
		{
			Name:           "example-latest",
			DisplayName:    "Example Latest",
			ReleaseDate:    "2026-07-24",
			AddedInVersion: "2.4.0",
			Status:         "stable",
		},
	}
	provider.Name = "openai"

	legacy := buildLegacyModelsProvider(provider, models)
	legacyModels, ok := legacy["models"].([]map[string]interface{})
	if !ok || len(legacyModels) != 1 {
		t.Fatalf("legacy models = %#v, want one model", legacy["models"])
	}

	if got := legacyModels[0]["release_date"]; got != "2026-07-24" {
		t.Fatalf("release_date = %#v, want %q", got, "2026-07-24")
	}
	if got := legacyModels[0]["added_in_version"]; got != "2.4.0" {
		t.Fatalf("added_in_version = %#v, want %q", got, "2.4.0")
	}
	if got := legacyModels[0]["publisher"]; got != "openai" {
		t.Fatalf("publisher = %#v, want %q", got, "openai")
	}
	if got := legacyModels[0]["canonical_model_id"]; got != "openai/example-latest" {
		t.Fatalf("canonical_model_id = %#v, want %q", got, "openai/example-latest")
	}
}
