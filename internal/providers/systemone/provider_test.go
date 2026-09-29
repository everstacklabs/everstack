package systemone

import (
	"github.com/everstacklabs/everstack/internal/providers/factory"
	"testing"
)

func TestFactoryKeyAndEndpointBoundaries(t *testing.T) {
	for _, name := range []string{"typesafe", "kev", "laya"} {
		f, _ := factory.Default.Get(name)
		if _, err := f(factory.AggregatedInput{}); err == nil {
			t.Fatalf("%s accepted missing key or endpoint", name)
		}
		if _, err := f(factory.AggregatedInput{BaseURL: "http://localhost:8000/v1", APIKeys: []factory.APIKeyInput{{KeyEncrypted: "secret", IsActive: true, Source: "platform"}}}); err == nil {
			t.Fatalf("%s accepted platform-funded key", name)
		}
	}
	for _, name := range []string{"kev", "laya"} {
		f, _ := factory.Default.Get(name)
		p, err := f(factory.AggregatedInput{BaseURL: "http://localhost:8000/v1", Models: []string{"enabled"}})
		if err != nil {
			t.Fatal(err)
		}
		if !p.SupportsModel("enabled") || p.SupportsModel("disabled") {
			t.Fatal("model allowlist ignored")
		}
	}
}
