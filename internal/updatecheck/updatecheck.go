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
	checkInterval = 24 * time.Hour
	apiBodyLimit  = 64 << 10
)

var (
	latestReleaseURL         = "https://api.github.com/repos/everstacklabs/everstack/releases/latest"
	latestReleaseRedirectURL = "https://github.com/everstacklabs/everstack/releases/latest"
	updateHTTPClient         = &http.Client{Timeout: 2 * time.Second}
	redirectHTTPClient       = &http.Client{
		Timeout: 2 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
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
	if !cache.LastChecked.IsZero() && time.Since(cache.LastChecked) < checkInterval {
		return check
	}

	done := make(chan struct{})
	check.done = done
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if latest := fetchLatestTag(ctx); latest != "" {
			check.mu.Lock()
			check.latest = latest
			check.mu.Unlock()
			writeCachedLatest(latest)
		}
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

// LatestVersion returns the newest published Everstack version. It prefers a
// fresh network result and falls back to the update check cache.
func LatestVersion(ctx context.Context) (string, error) {
	if latest := fetchLatestTag(ctx); latest != "" {
		writeCachedLatest(latest)
		return latest, nil
	}
	if latest := readCache().LatestTag; latest != "" {
		return latest, nil
	}
	return "", fmt.Errorf("could not determine the latest Everstack version")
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
	data, err := os.ReadFile(file)
	if err != nil {
		return cacheFile{}
	}
	var cache cacheFile
	if json.Unmarshal(data, &cache) != nil {
		return cacheFile{}
	}
	return cache
}

func writeCachedLatest(tag string) {
	file, dir := cachePath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	data, err := json.Marshal(cacheFile{LastChecked: time.Now(), LatestTag: tag})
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
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	dir = filepath.Join(base, "everstack")
	return filepath.Join(dir, "update-check.json"), dir
}

func fetchLatestTag(ctx context.Context) string {
	if tag := fetchLatestTagFromAPI(ctx); tag != "" {
		return tag
	}
	return fetchLatestTagFromRedirect(ctx)
}

func fetchLatestTagFromAPI(ctx context.Context) string {
	req, err := newReleaseRequest(ctx, latestReleaseURL)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := updateHTTPClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, apiBodyLimit+1))
	if err != nil || len(body) > apiBodyLimit {
		return ""
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	if json.Unmarshal(body, &release) != nil {
		return ""
	}
	return normalizeVersion(release.TagName)
}

func fetchLatestTagFromRedirect(ctx context.Context) string {
	req, err := newReleaseRequest(ctx, latestReleaseRedirectURL)
	if err != nil {
		return ""
	}
	resp, err := redirectHTTPClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return ""
	}
	location, err := resp.Location()
	if err != nil {
		return ""
	}
	const marker = "/releases/tag/"
	index := strings.LastIndex(location.Path, marker)
	if index < 0 {
		return ""
	}
	tag, err := url.PathUnescape(strings.TrimPrefix(location.Path[index:], marker))
	if err != nil || strings.Contains(tag, "/") {
		return ""
	}
	return normalizeVersion(tag)
}

func newReleaseRequest(ctx context.Context, requestURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "everstack-update-check")
	return req, nil
}
