package updatecheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

const (
	checkInterval = 24 * time.Hour
	// The installer publishes CLI binaries from everstacklabs/everstack. The
	// application repository is not the source of current CLI releases.
	githubLatestReleaseURL = "https://api.github.com/repos/everstacklabs/everstack/releases/latest"
	upgradeHelpURL         = "https://docs.everstack.ai/getting-started/installation"
)

var latestReleaseURL = githubLatestReleaseURL

type cacheFile struct {
	LastChecked time.Time `json:"lastChecked"`
	LatestTag   string    `json:"latestTag"`
}

// CheckForUpdate starts a non-blocking check for a newer Everstack version and
// prints a short message to stderr if one is available. It never fails the run.
func CheckForUpdate(currentVersion string) {
	// Allow opt-out. Return silently: announcing the opt-out on every single
	// invocation defeats the point of asking for quiet, and it polluted stderr
	// for scripted and CI callers that set this precisely to avoid noise.
	if strings.EqualFold(os.Getenv("EVS_NO_UPDATE_CHECK"), "1") || strings.EqualFold(os.Getenv("EVS_NO_UPDATE_CHECK"), "true") {
		return
	}

	go func() {
		defer func() { _ = recover() }()

		latest := readCachedLatest()
		if newerVersionAvailable(currentVersion, latest) {
			printHint(currentVersion, latest)
		}

		if !shouldCheckNetwork() {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if v := fetchLatestTag(ctx); v != "" {
			writeCachedLatest(v)
			if newerVersionAvailable(currentVersion, v) {
				printHint(currentVersion, v)
			}
		}
	}()
}

// LatestVersion returns the newest published Everstack version. It prefers a
// fresh network result and falls back to the update check cache.
func LatestVersion(ctx context.Context) (string, error) {
	if latest := fetchLatestTag(ctx); latest != "" {
		writeCachedLatest(latest)
		return latest, nil
	}
	if latest := readCachedLatest(); latest != "" {
		return latest, nil
	}
	return "", fmt.Errorf("could not determine the latest Everstack version")
}

func normalizeVersion(v string) string {
	// Accepts inputs like "v0.1.0", "0.1.0", "development-...", commit hashes, timestamps
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "v") {
		if semver.IsValid(v) {
			return v
		}
	} else if semver.IsValid("v" + v) {
		return "v" + v
	}
	return ""
}

func newerVersionAvailable(currentVersion, latestVersion string) bool {
	current := normalizeVersion(currentVersion)
	return current != "" && semver.IsValid(latestVersion) && semver.Compare(latestVersion, current) > 0
}

func shouldCheckNetwork() bool {
	cf, _ := cachePath()
	b, err := os.ReadFile(cf)
	if err != nil {
		return true
	}
	var c cacheFile
	if json.Unmarshal(b, &c) != nil {
		return true
	}
	return time.Since(c.LastChecked) >= checkInterval
}

func readCachedLatest() string {
	cf, _ := cachePath()
	b, err := os.ReadFile(cf)
	if err != nil {
		return ""
	}
	var c cacheFile
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	return c.LatestTag
}

func writeCachedLatest(tag string) {
	cf, dir := cachePath()
	_ = os.MkdirAll(dir, 0o755)
	b, _ := json.Marshal(cacheFile{LastChecked: time.Now(), LatestTag: tag})
	_ = os.WriteFile(cf, b, 0o644)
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "everstack-update-check")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return ""
	}
	var release struct {
		TagName string `json:"tag_name"`
	}
	if json.Unmarshal(body, &release) != nil {
		return ""
	}
	name := strings.TrimSpace(release.TagName)
	if !strings.HasPrefix(name, "v") {
		name = "v" + name
	}
	if !semver.IsValid(name) {
		return ""
	}
	return name
}

func printHint(current, latest string) {
	// Keep output minimal and unobtrusive
	fmt.Fprintf(os.Stderr, "\nA new Everstack version is available: %s (you have %s)\n", latest, current)
	fmt.Fprintf(os.Stderr, "Upgrade: curl -fsSL https://get.everstack.ai/install.sh | bash  (or: brew upgrade evs)\n")
	fmt.Fprintf(os.Stderr, "Details: %s\n", upgradeHelpURL)
	fmt.Fprintln(os.Stderr, "Disable checks with --no-update-check or EVS_NO_UPDATE_CHECK=1.")
}
