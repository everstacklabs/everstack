package provider_catalog

import (
	"reflect"
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
)

func TestSortModelsByReleaseDateNewestFirst(t *testing.T) {
	t.Parallel()

	models := []ModelMetadata{
		{Name: "undated-z", DisplayName: "Zulu"},
		{Name: "older", DisplayName: "Older", ReleaseDate: "2026-05-28"},
		{Name: "newest", DisplayName: "Newest", ReleaseDate: "2026-07-24"},
		{Name: "undated-a", DisplayName: "Alpha"},
		{Name: "middle", DisplayName: "Middle", ReleaseDate: "2026-06-29"},
	}

	sortModelsByReleaseDate(models)

	got := make([]string, 0, len(models))
	for _, model := range models {
		got = append(got, model.Name)
	}
	want := []string{"newest", "middle", "older", "undated-a", "undated-z"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("model order = %v, want %v", got, want)
	}
}

func TestCurrentCatalogExposesNewestOpenAIModelsFirst(t *testing.T) {
	t.Parallel()

	modelsYAML, providersYAML, err := validator.LoadCatalogFromDirectory("../../../model-catalog")
	if err != nil {
		t.Fatalf("load current catalog: %v", err)
	}
	models, err := validator.ParseModelsDefaults(modelsYAML)
	if err != nil {
		t.Fatalf("parse current models: %v", err)
	}
	var providers ProviderDefaultsConfig
	if err := validator.LoadYAMLIntoStruct(providersYAML, &providers); err != nil {
		t.Fatalf("parse current providers: %v", err)
	}

	service := &Service{
		catalog:   make(map[string]*ProviderCatalogEntry),
		models:    models,
		providers: &providers,
	}
	if err := service.buildCatalog(); err != nil {
		t.Fatalf("build current catalog: %v", err)
	}

	openAI, ok := service.GetProvider("openai")
	if !ok {
		t.Fatal("OpenAI provider not found")
	}
	if len(openAI.Models) < 4 {
		t.Fatalf("OpenAI model count = %d, want at least 4", len(openAI.Models))
	}
	got := make([]string, 0, 4)
	for _, model := range openAI.Models[:4] {
		got = append(got, model.Name)
	}
	want := []string{"gpt-5.6", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("newest OpenAI models = %v, want %v", got, want)
	}
	if got := openAI.Models[0].AddedInVersion; got != "2.4.0" {
		t.Fatalf("newest model added version = %q, want 2.4.0", got)
	}
}
