package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// DefaultAPIBaseURL is GitHub's REST API root.
const DefaultAPIBaseURL = "https://api.github.com"

// apiBaseFromEnv is the REST API root: EVS_GITHUB_API_URL when it is a valid
// http(s) URL with no query or fragment, else DefaultAPIBaseURL (with a
// warning when it was set but unusable). It is an operator setting for
// tests and previews against a fake GitHub, never a tenant one. Web URLs
// (links, settings pages, the link parser) stay github.com, so it is not
// GitHub Enterprise support.
func apiBaseFromEnv() string {
	v, err := normalizeAPIBase(os.Getenv("EVS_GITHUB_API_URL"))
	if err != nil {
		badAPIBaseOnce.Do(func() {
			logger.WithFields("error", err.Error()).Warn("github: EVS_GITHUB_API_URL is not a usable URL; using " + DefaultAPIBaseURL)
		})
	}
	if err == nil && v != "" {
		return v
	}
	return DefaultAPIBaseURL
}

var badAPIBaseOnce sync.Once

// LogAPIBaseOverride warns at startup when EVS_GITHUB_API_URL is set: every
// App credential and installation token then goes to that host.
func LogAPIBaseOverride() {
	raw := strings.TrimSpace(os.Getenv("EVS_GITHUB_API_URL"))
	if raw == "" {
		return
	}
	if v, err := normalizeAPIBase(raw); err == nil {
		logger.Warn("github: EVS_GITHUB_API_URL is set; GitHub API calls, App tokens included, go to " + v + " instead of " + DefaultAPIBaseURL)
	} else {
		logger.WithFields("error", err.Error()).Warn("github: EVS_GITHUB_API_URL is set but not usable; using " + DefaultAPIBaseURL)
	}
}

// normalizeAPIBase accepts an https URL, or an http one on a loopback host
// (a local fake GitHub), with no userinfo, query or fragment.
func normalizeAPIBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("github: invalid API base URL %q", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !loopbackHost(u.Hostname()) {
			return "", fmt.Errorf("github: API base URL %q is plain http on a non-loopback host", raw)
		}
	default:
		return "", fmt.Errorf("github: invalid API base URL %q", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// SetAPIBaseURL points the client at another REST API root. For tests and
// previews against a fake GitHub.
func (a *App) SetAPIBaseURL(raw string) error {
	v, err := normalizeAPIBase(raw)
	if err != nil {
		return err
	}
	if v == "" {
		v = DefaultAPIBaseURL
	}
	a.apiBase = v
	return nil
}

// ─── Names ───────────────────────────────────────────────────────────

// githubRepoNamePattern is GitHub's repository name alphabet: letters,
// digits, '.', '_' and '-', at most 100 characters.
var githubRepoNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

// ValidOwner reports whether s is a GitHub user or organization login.
func ValidOwner(s string) bool {
	return len(s) <= maxGitHubOwnerLength && githubOwnerPattern.MatchString(s)
}

// ValidRepoName reports whether s is a GitHub repository name. "." and ".."
// are refused: url.PathEscape leaves them alone, and in a path they would
// walk up.
func ValidRepoName(s string) bool {
	return githubRepoNamePattern.MatchString(s) && s != "." && s != ".."
}

// SplitFullName splits "owner/name" and validates both parts.
func SplitFullName(full string) (owner, repo string, err error) {
	parts := strings.Split(strings.TrimSpace(full), "/")
	if len(parts) != 2 || !ValidOwner(parts[0]) || !ValidRepoName(parts[1]) {
		return "", "", fmt.Errorf("github: %q is not an owner/name repository", full)
	}
	return parts[0], parts[1], nil
}

// repoPath is /repos/{owner}/{repo}, both validated and path-escaped.
func repoPath(owner, repo string) (string, error) {
	if !ValidOwner(owner) || !ValidRepoName(repo) {
		return "", fmt.Errorf("github: invalid repository %q/%q", owner, repo)
	}
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo), nil
}

// ─── Errors ──────────────────────────────────────────────────────────

// APIError is a non-success response from the GitHub API. Message is
// GitHub's own message field, at most 200 characters; callers map Status to
// their own wording rather than showing it.
type APIError struct {
	Status  int
	Message string
	// RateLimited: GitHub refused for rate limiting (429, or 403 with
	// X-RateLimit-Remaining 0 or a Retry-After), not for permissions.
	RateLimited bool
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("github: API returned status %d", e.Status)
	}
	return fmt.Sprintf("github: API returned status %d: %s", e.Status, e.Message)
}

// StatusOf is the HTTP status of a GitHub API error, or 0.
func StatusOf(err error) int {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status
	}
	return 0
}

func rateLimited(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.RateLimited
}

// ErrMalformedResponse: GitHub answered with something that is not the
// expected object.
var ErrMalformedResponse = errors.New("github: malformed API response")

// maxAPIResponse caps one API response read.
const maxAPIResponse = 4 << 20

// call sends one API request and decodes a successful JSON response into
// out. auth is the full Authorization header value.
func (a *App) call(ctx context.Context, method, path, auth string, body any, want int, out any) error {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.apiBase+path, rdr)
	if err != nil {
		return fmt.Errorf("github: build request: %w", err)
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("github: request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var msg struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &msg)
		m := strings.TrimSpace(msg.Message)
		if len(m) > 200 {
			m = m[:200]
		}
		limited := resp.StatusCode == http.StatusTooManyRequests ||
			(resp.StatusCode == http.StatusForbidden &&
				(resp.Header.Get("X-RateLimit-Remaining") == "0" || resp.Header.Get("Retry-After") != ""))
		return &APIError{Status: resp.StatusCode, Message: strings.ToValidUTF8(m, ""), RateLimited: limited}
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAPIResponse)).Decode(out); err != nil {
		return fmt.Errorf("%w: %v", ErrMalformedResponse, err)
	}
	return nil
}

func (a *App) callAsApp(ctx context.Context, method, path string, want int, out any) error {
	jwtToken, err := a.generateJWT()
	if err != nil {
		return fmt.Errorf("github: failed to generate JWT: %w", err)
	}
	return a.call(ctx, method, path, "Bearer "+jwtToken, nil, want, out)
}

// callAsInstallation sends a request with an installation token. A 401 or
// 403 with a cached token is retried once with a fresh one: a token keeps the
// permissions it was minted with, so one minted before the installation
// approved a new permission is refused until it is replaced.
func (a *App) callAsInstallation(ctx context.Context, installationID int64, method, path string, body any, want int, out any) error {
	for attempt := 0; ; attempt++ {
		token, err := a.GetInstallationToken(ctx, installationID)
		if err != nil {
			return err
		}
		err = a.call(ctx, method, path, "token "+token, body, want, out)
		// A rate-limited 403 is not a stale token: retrying only spends
		// more of the limit.
		if s := StatusOf(err); attempt == 0 && !rateLimited(err) && (s == http.StatusUnauthorized || s == http.StatusForbidden) {
			a.InvalidateToken(installationID)
			continue
		}
		return err
	}
}

// ─── App and installation reads (App JWT) ────────────────────────────

// Account is a GitHub user or organization.
type Account struct {
	Login string `json:"login"`
	// Type is "Organization" or "User".
	Type string `json:"type"`
}

// AppInfo is GET /app: the App as its owner configured it.
type AppInfo struct {
	ID          int64             `json:"id"`
	Slug        string            `json:"slug"`
	Name        string            `json:"name"`
	HTMLURL     string            `json:"html_url"`
	Owner       Account           `json:"owner"`
	Permissions map[string]string `json:"permissions"`
	Events      []string          `json:"events"`
}

// GetApp reads the App itself with the App JWT.
func (a *App) GetApp(ctx context.Context) (*AppInfo, error) {
	var info AppInfo
	if err := a.callAsApp(ctx, http.MethodGet, "/app", http.StatusOK, &info); err != nil {
		return nil, err
	}
	if info.ID <= 0 {
		return nil, fmt.Errorf("%w: app without an id", ErrMalformedResponse)
	}
	return &info, nil
}

// InstallationInfo is GET /app/installations/{id}: what the installation
// approved.
type InstallationInfo struct {
	ID                  int64             `json:"id"`
	AppID               int64             `json:"app_id"`
	Account             Account           `json:"account"`
	Permissions         map[string]string `json:"permissions"`
	Events              []string          `json:"events"`
	HTMLURL             string            `json:"html_url"`
	RepositorySelection string            `json:"repository_selection"`
	SuspendedAt         *time.Time        `json:"suspended_at"`
}

// GetInstallationInfo reads one installation of this App with the App JWT.
func (a *App) GetInstallationInfo(ctx context.Context, installationID int64) (*InstallationInfo, error) {
	if installationID <= 0 {
		return nil, fmt.Errorf("github: invalid installation id %d", installationID)
	}
	var info InstallationInfo
	path := "/app/installations/" + strconv.FormatInt(installationID, 10)
	if err := a.callAsApp(ctx, http.MethodGet, path, http.StatusOK, &info); err != nil {
		return nil, err
	}
	if info.ID != installationID {
		return nil, fmt.Errorf("%w: installation id %d, asked for %d", ErrMalformedResponse, info.ID, installationID)
	}
	return &info, nil
}

// ─── Installation repositories ───────────────────────────────────────

// ListSelectedRepositories lists every repository the installation has
// selected (GET /installation/repositories), up to max. truncated says the
// installation has more. This is the installation's own list: a public
// repository the token can merely read is not on it.
func (a *App) ListSelectedRepositories(ctx context.Context, installationID int64, max int) (repos []Repository, truncated bool, err error) {
	const perPage = 100
	if max <= 0 {
		max = 1000
	}
	for page := 1; ; page++ {
		var result struct {
			TotalCount   int          `json:"total_count"`
			Repositories []Repository `json:"repositories"`
		}
		path := fmt.Sprintf("/installation/repositories?per_page=%d&page=%d", perPage, page)
		if err := a.callAsInstallation(ctx, installationID, http.MethodGet, path, nil, http.StatusOK, &result); err != nil {
			return nil, false, err
		}
		for _, r := range result.Repositories {
			if r.ID <= 0 || r.FullName == "" {
				return nil, false, fmt.Errorf("%w: repository without an id or name", ErrMalformedResponse)
			}
			if len(repos) == max {
				return repos, true, nil
			}
			repos = append(repos, r)
		}
		if len(result.Repositories) < perPage || (result.TotalCount > 0 && len(repos) >= result.TotalCount) {
			return repos, false, nil
		}
	}
}

// ─── Issues and pull requests (installation token) ───────────────────

// IssueRef is a GitHub issue as the issues API returns it. PullRequest is
// set when the number is a pull request.
type IssueRef struct {
	ID          int64  `json:"id"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	State       string `json:"state"`
	StateReason string `json:"state_reason"`
	HTMLURL     string `json:"html_url"`
	PullRequest *struct {
		HTMLURL  string     `json:"html_url"`
		MergedAt *time.Time `json:"merged_at"`
	} `json:"pull_request"`
}

func (r *IssueRef) valid() error {
	if r.ID <= 0 || r.Number <= 0 || (r.State != "open" && r.State != "closed") {
		return fmt.Errorf("%w: issue without an id, number or state", ErrMalformedResponse)
	}
	return nil
}

// PullRequestRef is a GitHub pull request.
type PullRequestRef struct {
	ID       int64      `json:"id"`
	Number   int        `json:"number"`
	Title    string     `json:"title"`
	State    string     `json:"state"`
	HTMLURL  string     `json:"html_url"`
	Merged   bool       `json:"merged"`
	MergedAt *time.Time `json:"merged_at"`
}

// CreateIssue opens an issue in owner/repo.
func (a *App) CreateIssue(ctx context.Context, installationID int64, owner, repo, title, body string) (*IssueRef, error) {
	base, err := repoPath(owner, repo)
	if err != nil {
		return nil, err
	}
	var out IssueRef
	payload := map[string]string{"title": title, "body": body}
	if err := a.callAsInstallation(ctx, installationID, http.MethodPost, base+"/issues", payload, http.StatusCreated, &out); err != nil {
		return nil, err
	}
	if err := out.valid(); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetIssue reads issue (or pull request) number in owner/repo through the
// issues API.
func (a *App) GetIssue(ctx context.Context, installationID int64, owner, repo string, number int) (*IssueRef, error) {
	base, err := repoPath(owner, repo)
	if err != nil {
		return nil, err
	}
	if number <= 0 {
		return nil, fmt.Errorf("github: invalid issue number %d", number)
	}
	var out IssueRef
	if err := a.callAsInstallation(ctx, installationID, http.MethodGet, base+"/issues/"+strconv.Itoa(number), nil, http.StatusOK, &out); err != nil {
		return nil, err
	}
	if err := out.valid(); err != nil {
		return nil, err
	}
	if out.Number != number {
		return nil, fmt.Errorf("%w: issue %d, asked for %d", ErrMalformedResponse, out.Number, number)
	}
	return &out, nil
}

// GetPullRequest reads pull request number in owner/repo.
func (a *App) GetPullRequest(ctx context.Context, installationID int64, owner, repo string, number int) (*PullRequestRef, error) {
	base, err := repoPath(owner, repo)
	if err != nil {
		return nil, err
	}
	if number <= 0 {
		return nil, fmt.Errorf("github: invalid pull request number %d", number)
	}
	var out PullRequestRef
	if err := a.callAsInstallation(ctx, installationID, http.MethodGet, base+"/pulls/"+strconv.Itoa(number), nil, http.StatusOK, &out); err != nil {
		return nil, err
	}
	if out.ID <= 0 || out.Number != number || (out.State != "open" && out.State != "closed") {
		return nil, fmt.Errorf("%w: pull request without an id, number or state", ErrMalformedResponse)
	}
	return &out, nil
}
