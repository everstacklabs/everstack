package github

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/sirupsen/logrus"
)

func TestScopedRepositoryRevocationLogsFailureWithoutToken(t *testing.T) {
	const token = "test-installation-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/installation/token" || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("expected a scoped-token revocation")
		}
		http.Error(w, token, http.StatusServiceUnavailable)
	}))
	defer server.Close()

	var output bytes.Buffer
	previous := logrus.StandardLogger().Out
	logger.SetOutput(&output)
	t.Cleanup(func() { logger.SetOutput(previous) })
	access := &RepositoryAccess{app: &App{apiBase: server.URL, httpClient: server.Client()}, token: token}
	access.Close(t.Context())
	if logs := output.String(); !strings.Contains(logs, "could not revoke sandbox repository token") || strings.Contains(logs, token) {
		t.Fatal("expected a warning that omits the credential and response body")
	}
}

func TestScopedCommitResponseSizeLimit(t *testing.T) {
	const token = "test-installation-token"
	const subject = "Subject"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		message := subject
		switch r.URL.Path {
		case "/repos/example/repo/git/commits/commit":
		case "/repos/example/repo/git/commits/large":
			message = strings.Repeat("x", 1<<20)
		case "/repos/example/repo/commits/commit":
			// The REST commit endpoint can exceed the cap due to patches.
			_ = json.NewEncoder(w).Encode(map[string]any{"files": []map[string]string{{"patch": strings.Repeat("x", 1<<20)}}})
			return
		default:
			t.Errorf("unexpected commit endpoint %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("commit endpoint did not use the scoped token")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"message": message, "author": map[string]string{"name": "Test"},
		})
	}))
	defer server.Close()

	access := &RepositoryAccess{
		app: &App{apiBase: server.URL, httpClient: server.Client()}, token: token,
		repo: Repository{FullName: "example/repo"},
	}
	if got, err := access.Commit(t.Context(), "commit"); err != nil || got.Message != subject || got.Author != "Test" {
		t.Fatalf("normal commit metadata: %+v %v", got, err)
	}
	if _, err := access.Commit(t.Context(), "large"); !errors.Is(err, ErrRepositoryAccess) {
		t.Fatalf("oversize GitHub response error: %v", err)
	}
}
