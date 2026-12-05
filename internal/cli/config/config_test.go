package config_test

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/cli/config"
)

func TestResolveDoesNotInventACloudResourceEndpoint(t *testing.T) {
	t.Setenv("EVS_API_URL", "")

	resolved := config.Resolve(&config.Config{
		ActiveContext: "default",
		Contexts:      map[string]config.Context{},
	}, "", "", "", "", "")

	if resolved.APIURL != "" {
		t.Fatalf("API URL = %q, want no endpoint until the user selects one", resolved.APIURL)
	}
}

func TestCloudURLDoesNotSetDefaultAPIURL(t *testing.T) {
	t.Setenv("EVS_CLOUD_URL", "")
	t.Setenv("EVS_API_URL", "")
	if got := config.CloudURL(); got != "https://app.everstack.ai" {
		t.Fatalf("CloudURL = %q, want Everstack Cloud", got)
	}
	t.Setenv("EVS_CLOUD_URL", " https://app-dev.everstack.ai/// ")
	if got := config.CloudURL(); got != "https://app-dev.everstack.ai" {
		t.Fatalf("CloudURL = %q, want normalized override", got)
	}
	if got := config.Resolve(nil, "", "", "", "", "").APIURL; got != "" {
		t.Fatalf("default resolved API URL = %q, want empty", got)
	}
}
