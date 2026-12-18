package github

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

var (
	ErrRepositoryAccess    = errors.New("GitHub installation cannot access this repository")
	ErrRepositoryNotPublic = errors.New("GitHub repository was not found publicly")
)

// PublicRepository confirms visibility without using an installation credential.
func (a *App) PublicRepository(ctx context.Context, owner, name string) (*Repository, error) {
	var result struct {
		Repository
		Private *bool `json:"private"`
	}
	if err := a.repositoryRequest(ctx, http.MethodGet, "/repos/"+owner+"/"+name, "", nil, http.StatusOK, &result); err != nil {
		return nil, err
	}
	if result.Private == nil || !strings.EqualFold(result.FullName, owner+"/"+name) {
		return nil, ErrRepositoryAccess
	}
	if *result.Private {
		return nil, ErrRepositoryNotPublic
	}
	return &result.Repository, nil
}

// RepositoryAccess is a short-lived read credential for a single repository.
// It is issued separately from the cache of installation-wide tokens.
type RepositoryAccess struct {
	app      *App
	token    string
	repo     Repository
	pinnedID int64
}

func (a *App) OpenRepository(ctx context.Context, installationID int64, owner, name string) (*RepositoryAccess, error) {
	jwtToken, err := a.generateJWT()
	if err != nil {
		return nil, ErrRepositoryAccess
	}
	body, err := json.Marshal(map[string]any{
		"repositories": []string{name},
		"permissions":  map[string]string{"contents": "read"},
	})
	if err != nil {
		return nil, ErrRepositoryAccess
	}
	var result struct {
		Token        string            `json:"token"`
		ExpiresAt    time.Time         `json:"expires_at"`
		Permissions  map[string]string `json:"permissions"`
		Repositories []Repository      `json:"repositories"`
	}
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installationID)
	if err := a.repositoryRequest(ctx, http.MethodPost, path, jwtToken, body, http.StatusCreated, &result); err != nil {
		return nil, err
	}
	access := &RepositoryAccess{app: a, token: result.Token}
	// The API accepts a short name. Verify that it granted exactly the
	// requested owner/name and read permissions before forwarding a token.
	if result.Token == "" || !result.ExpiresAt.After(time.Now()) ||
		len(result.Repositories) != 1 || !strings.EqualFold(result.Repositories[0].FullName, owner+"/"+name) ||
		result.Permissions["contents"] != "read" {
		access.Close(ctx)
		return nil, ErrRepositoryAccess
	}
	for permission, value := range result.Permissions {
		if (permission != "contents" && permission != "metadata") || value != "read" {
			access.Close(ctx)
			return nil, ErrRepositoryAccess
		}
	}
	access.repo = result.Repositories[0]
	return access, nil
}

func (r *RepositoryAccess) RepositoryName() string { return r.repo.FullName }

// Repository retrieves metadata using only the scoped checkout credential.
func (r *RepositoryAccess) Repository(ctx context.Context) (*Repository, error) {
	var repo Repository
	if err := r.app.repositoryRequest(ctx, http.MethodGet, "/repos/"+r.repo.FullName, r.token, nil, http.StatusOK, &repo); err != nil {
		return nil, err
	}
	if !strings.EqualFold(repo.FullName, r.repo.FullName) || repo.Size < 0 || (r.pinnedID != 0 && repo.ID != r.pinnedID) {
		return nil, ErrRepositoryAccess
	}
	return &repo, nil
}

func (r *RepositoryAccess) HTTPHeader() string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+r.token))
}

// Close revokes a scoped token when checkout is done, even after request cancellation.
func (r *RepositoryAccess) Close(ctx context.Context) {
	if r == nil || r.token == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := r.app.repositoryRequest(ctx, http.MethodDelete, "/installation/token", r.token, nil, http.StatusNoContent, nil); err != nil {
		logger.New().Warn("github: could not revoke sandbox repository token")
	}
}

type CommitDetails struct {
	Message string
	Author  string
}

func (r *RepositoryAccess) Commit(ctx context.Context, sha string) (CommitDetails, error) {
	var result struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
		} `json:"author"`
	}
	// The Git data endpoint returns the commit object without file patches.
	if err := r.app.repositoryRequest(ctx, http.MethodGet, "/repos/"+r.repo.FullName+"/git/commits/"+sha, r.token, nil, http.StatusOK, &result); err != nil {
		return CommitDetails{}, err
	}
	return CommitDetails{
		Message: r.Redact(result.Message),
		Author:  r.Redact(result.Author.Name),
	}, nil
}

func (r *RepositoryAccess) Redact(value string) string {
	if r == nil || r.token == "" {
		return value
	}
	header := r.HTTPHeader()
	return strings.NewReplacer(header, "[REDACTED]", strings.TrimPrefix(header, "Authorization: Basic "), "[REDACTED]", r.token, "[REDACTED]").Replace(value)
}

// Never return API response bodies or transport diagnostics from this path.
// They could contain reflected credentials.
func (a *App) repositoryRequest(ctx context.Context, method, path, credential string, body []byte, status int, result any) error {
	req, err := http.NewRequestWithContext(ctx, method, a.apiBase+path, bytes.NewReader(body))
	if err != nil {
		return ErrRepositoryAccess
	}
	if credential != "" {
		req.Header.Set("Authorization", "Bearer "+credential)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if len(body) != 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *a.httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return ErrRepositoryAccess
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && credential == "" {
		return ErrRepositoryNotPublic
	}
	if resp.StatusCode != status {
		return ErrRepositoryAccess
	}
	const maxRepositoryResponseBytes = 1 << 20
	if result != nil && json.NewDecoder(io.LimitReader(resp.Body, maxRepositoryResponseBytes)).Decode(result) != nil {
		return ErrRepositoryAccess
	}
	return nil
}
