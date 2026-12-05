package gateway

import "testing"

func TestConfiguredModelsPreservesOrderAndOwnership(t *testing.T) {
	routes := []ConfiguredModel{{ProviderName: "anthropic", ModelName: "z-first"}, {ProviderName: "anthropic", ModelName: "a-second"}}
	router := NewRouter(NewRegistry(), nil)
	router.SetConfiguredModels(routes)
	routes[0].ModelName = "mutated"
	copy := router.ConfiguredModels()
	if copy[0].ModelName != "z-first" || copy[1].ModelName != "a-second" {
		t.Fatalf("%v", copy)
	}
	copy[0].ModelName = "mutated again"
	if router.ConfiguredModels()[0].ModelName != "z-first" {
		t.Fatal("accessor exposed routes")
	}
}
