package github

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestInstallationRepositorySearchAcrossPages(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/installation/repositories" || r.Header.Get("Authorization") != "token fixture" {
			t.Errorf("unexpected repository lookup: %s", r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		repos := make([]Repository, 100)
		if page == 2 {
			repos = []Repository{{Name: "one", FullName: "org/one-deploy"}, {Name: "two", FullName: "org/two-deploy", Private: true}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"total_count": 102, "repositories": repos})
	}))
	defer server.Close()
	app := &App{apiBase: server.URL, httpClient: server.Client(), tokenCache: map[int64]*cachedToken{
		42: {Token: "fixture", ExpiresAt: time.Now().Add(time.Hour)},
	}}
	store := &Store{}
	for page, name := range []string{"one", "two"} {
		repos, total, err := store.ListRepositories(t.Context(), app, "tenant", 42, page+1, 1, " Deploy ")
		if err != nil || total != 2 || len(repos) != 1 || repos[0].Name != name {
			t.Fatalf("filtered page %d: %+v, total=%d, error=%v", page+1, repos, total, err)
		}
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("cached search made %d API requests, want 2", n)
	}
	if _, _, err := store.ListRepositories(t.Context(), app, "another", 42, 1, 1, "deploy"); err != nil || calls.Load() != 4 {
		t.Fatalf("search cache crossed tenant scope: %d requests, %v", calls.Load(), err)
	}
}
