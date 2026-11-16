// Package updatecheck provides cached release checks for the evs CLI.
package updatecheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

const (
	checkInterval         = 24 * time.Hour
	foregroundLookupLimit = 15 * time.Second
	apiBodyLimit          = 64 << 10
	cacheFileLimit        = 64 << 10
)

var (
	latestReleaseURL         = "https://api.github.com/repos/everstacklabs/everstack/releases/latest"
	latestReleaseRedirectURL = "https://github.com/everstacklabs/everstack/releases/latest"
	updateHTTPClient         = &http.Client{Timeout: 2 * time.Second, CheckRedirect: httpsOnlyRedirect}
	redirectHTTPClient       = &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	foregroundHTTPClient         = &http.Client{Timeout: foregroundLookupLimit, CheckRedirect: httpsOnlyRedirect}
	foregroundRedirectHTTPClient = &http.Client{
		Timeout: foregroundLookupLimit,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	userCacheDir = os.UserCacheDir
)

type cacheFile struct {
	LastChecked time.Time `json:"lastChecked"`
	LatestTag   string    `json:"latestTag"`
}

// Check tracks the cached and possibly refreshed latest release for one run.
type Check struct {
	current string
	done    <-chan struct{}

	mu     sync.RWMutex
	latest string
}

// Start reads the release cache and starts a refresh when it is stale. It
// returns nil when automatic checks are disabled.
func Start(currentVersion string) *Check {
	if updateChecksDisabled() {
		return nil
	}
	cache := readCache()
	check := &Check{current: currentVersion, latest: cache.LatestTag}
	now := time.Now()
	if !cache.LastChecked.IsZero() && !cache.LastChecked.After(now) && now.Sub(cache.LastChecked) < checkInterval {
		return check
	}

	done := make(chan struct{})
	check.done = done
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		latest, _ := fetchLatestTagWithClients(ctx, updateHTTPClient, redirectHTTPClient)
		if latest != "" {
			check.mu.Lock()
			check.latest = latest
			check.mu.Unlock()
			cache.LatestTag = latest
		}
		cache.LastChecked = time.Now()
		writeCache(cache)
	}()
	return check
}

// Hint returns an update notice when a newer release is known. If a refresh is
// running, it waits no longer than the requested duration for that refresh.
func (c *Check) Hint(wait time.Duration) string {
	if c == nil {
		return ""
	}
	if latest := c.knownLatest(); newerVersionAvailable(c.current, latest) {
		return hintText(c.current, latest)
	}
	if c.done != nil && wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-c.done:
		case <-timer.C:
		}
	}
	latest := c.knownLatest()
	if !newerVersionAvailable(c.current, latest) {
		return ""
	}
	return hintText(c.current, latest)
}

func (c *Check) knownLatest() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.latest
}

func hintText(current, latest string) string {
	return fmt.Sprintf("A new evs release is available: %s -> %s", current, latest)
}

// LatestVersion returns the newest published Everstack version from a fresh
// network lookup. It never falls back to the background update cache.
func LatestVersion(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, foregroundLookupLimit)
	defer cancel()
	latest, err := fetchLatestTagWithClients(ctx, foregroundHTTPClient, foregroundRedirectHTTPClient)
	if err != nil {
		return "", err
	}
	writeCachedLatest(latest)
	return latest, nil
}

// UpgradeCommand selects an update command for the resolved evs executable.
func UpgradeCommand(resolvedExecPath string) string {
	if strings.Contains(filepath.ToSlash(resolvedExecPath), "/Cellar/") {
		return "brew upgrade everstacklabs/tap/evs"
	}
	if directoryWritable(filepath.Dir(resolvedExecPath)) {
		return "evs update"
	}
	return "curl -fsSL https://get.everstack.ai/install.sh | bash"
}

func directoryWritable(dir string) bool {
	file, err := os.CreateTemp(dir, ".evs-update-*")
	if err != nil {
		return false
	}
	name := file.Name()
	closeErr := file.Close()
	removeErr := os.Remove(name)
	return closeErr == nil && removeErr == nil
}

func updateChecksDisabled() bool {
	value := os.Getenv("EVS_NO_UPDATE_CHECK")
	return strings.EqualFold(value, "1") || strings.EqualFold(value, "true")
}

func normalizeVersion(version string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return ""
	}
	if strings.HasPrefix(version, "v") {
		if semver.IsValid(version) {
			return version
		}
	} else if semver.IsValid("v" + version) {
		return "v" + version
	}
	return ""
}

func newerVersionAvailable(currentVersion, latestVersion string) bool {
	current := normalizeVersion(currentVersion)
	return current != "" && semver.IsValid(latestVersion) && semver.Compare(latestVersion, current) > 0
}

func readCache() cacheFile {
	file, _ := cachePath()
	if file == "" {
		return cacheFile{}
	}
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > cacheFileLimit {
		return cacheFile{}
	}
	handle, err := os.Open(file)
	if err != nil {
		return cacheFile{}
	}
	defer handle.Close()
	data, err := io.ReadAll(io.LimitReader(handle, cacheFileLimit+1))
	if err != nil || len(data) > cacheFileLimit {
		return cacheFile{}
	}
	var cache cacheFile
	if json.Unmarshal(data, &cache) != nil {
		return cacheFile{}
	}
	return cache
}

func writeCachedLatest(tag string) {
	writeCache(cacheFile{LastChecked: time.Now(), LatestTag: tag})
}

func writeCache(cache cacheFile) {
	file, dir := cachePath()
	if file == "" || dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	data, err := json.Marshal(cache)
	if err != nil {
		return
	}
	temporary, err := os.CreateTemp(dir, ".update-check-*")
	if err != nil {
		return
	}
	name := temporary.Name()
	defer os.Remove(name)
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return
	}
	if err := temporary.Close(); err != nil {
		return
	}
	_ = os.Chmod(name, 0o644)
	_ = os.Rename(name, file)
}

func cachePath() (filePath, dir string) {
	base, err := userCacheDir()
	if err != nil || base == "" {
		return "", ""
	}
	dir = filepath.Join(base, "everstack")
	return filepath.Join(dir, "update-check.json"), dir
}

func fetchLatestTag(ctx context.Context) string {
	tag, _ := fetchLatestTagWithClients(ctx, updateHTTPClient, redirectHTTPClient)
	return tag
}

func fetchLatestTagWithClients(ctx context.Context, apiClient, redirectClient *http.Client) (string, error) {
	if tag, err := fetchLatestTagFromAPI(ctx, apiClient); err == nil {
		return tag, nil
	} else {
		apiErr := err
		tag, redirectErr := fetchLatestTagFromRedirect(ctx, redirectClient)
		if redirectErr == nil {
			return tag, nil
		}
		return "", fmt.Errorf("GitHub release API failed: %v; release redirect failed: %w", apiErr, redirectErr)
	}
}

func fetchLatestTagFromAPI(ctx context.Context, client *http.Client) (string, error) {
	req, err := newReleaseRequest(ctx, latestReleaseURL)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("request %s: %s", latestReleaseURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, apiBodyLimit+1))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", latestReleaseURL, err)
	}
	if len(body) > apiBodyLimit {
		return "", fmt.Errorf("response from %s exceeds 64 KiB", latestReleaseURL)
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return "", fmt.Errorf("decode %s: %w", latestReleaseURL, err)
	}
	tag := normalizeVersion(release.TagName)
	if tag == "" {
		return "", fmt.Errorf("response from %s has an invalid release tag %q", latestReleaseURL, release.TagName)
	}
	return tag, nil
}

func fetchLatestTagFromRedirect(ctx context.Context, client *http.Client) (string, error) {
	req, err := newReleaseRequest(ctx, latestReleaseRedirectURL)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", fmt.Errorf("request %s: %s", latestReleaseRedirectURL, resp.Status)
	}
	location, err := resp.Location()
	if err != nil {
		return "", fmt.Errorf("read release redirect: %w", err)
	}
	if !strings.EqualFold(location.Scheme, "https") {
		return "", fmt.Errorf("refuse non-https release redirect to %s", location.String())
	}
	const marker = "/releases/tag/"
	index := strings.LastIndex(location.Path, marker)
	if index < 0 {
		return "", fmt.Errorf("release redirect %s does not contain %s", location.String(), marker)
	}
	tag, err := url.PathUnescape(strings.TrimPrefix(location.Path[index:], marker))
	if err != nil || strings.Contains(tag, "/") {
		return "", fmt.Errorf("release redirect contains an invalid tag")
	}
	normalized := normalizeVersion(tag)
	if normalized == "" {
		return "", fmt.Errorf("release redirect contains an invalid tag %q", tag)
	}
	return normalized, nil
}

func httpsOnlyRedirect(req *http.Request, _ []*http.Request) error {
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return fmt.Errorf("refuse non-https redirect to %s", req.URL.String())
	}
	return nil
}

func newReleaseRequest(ctx context.Context, requestURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "everstack-update-check")
	return req, nil
}
