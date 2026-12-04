package v1

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/factory"
)

func TestBootstrapPublishesOrderedModelsWithRuntimeProviderName(t *testing.T) {
	previous := factory.Default
	factory.Default = factory.NewRegistry()
	t.Cleanup(func() { factory.Default = previous })
	factory.Default.Register("google", func(in factory.AggregatedInput) (gw.Provider, error) {
		return &gw.ProviderAdapter{ProviderName: "gemini", SupportedModelFunc: func(string) bool { return true }}, nil
	})
	s := &Server{ctx: context.Background(), cfg: &validator.GatewayConfig{Models: []validator.ModelConfig{
		{Provider: "google", Model: []string{"z-first", "a-second"}},
	}}}
	s.bootstrapFromConfig()
	reg, router, err := s.ProviderBundleForRequest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	models := router.ConfiguredModels()
	if len(models) != 2 || models[0].ProviderName != "google" || models[0].RuntimeProviderName != "gemini" || models[0].ModelName != "z-first" || models[1].ModelName != "a-second" {
		t.Fatalf("%v", models)
	}
	if _, ok := reg.Get(models[0].RuntimeProviderName); !ok {
		t.Fatal("configured model does not identify a registered provider")
	}
	p, route, err := router.ResolveWithContext(context.Background(), "@"+models[0].RuntimeProviderName+"/"+models[0].ModelName)
	if err != nil || p.Name() != "gemini" || route.ModelName != "z-first" {
		t.Fatalf("provider=%v route=%+v error=%v", p, route, err)
	}
}
