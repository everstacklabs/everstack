package updatecheck

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchLatestTagUsesReleaseRepositoryResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "everstack-update-check" {
			t.Errorf("User-Agent = %q", got)
		}
		fmt.Fprint(w, `{"tag_name":"v0.1.45"}`)
	}))
	defer server.Close()
	previousURL := latestReleaseURL
	latestReleaseURL = server.URL
	t.Cleanup(func() { latestReleaseURL = previousURL })

	if got := fetchLatestTag(context.Background()); got != "v0.1.45" {
		t.Fatalf("fetchLatestTag() = %q", got)
	}
}

func TestNewerVersionAvailableIgnoresDevelopmentBuilds(t *testing.T) {
	for _, current := range []string{"", "prod/2026.11.11", "development-a1b2c3d", "2026-11-11T10:00:00Z"} {
		if newerVersionAvailable(current, "v0.1.45") {
			t.Fatalf("newerVersionAvailable(%q) = true", current)
		}
	}
	if !newerVersionAvailable("v0.1.44", "v0.1.45") {
		t.Fatal("stable older version was not recognized")
	}
}
