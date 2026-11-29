package updatecheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestFetchLatestTagUsesReleaseRepositoryResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "everstack-update-check" {
			t.Errorf("User-Agent = %q", got)
		}
		fmt.Fprint(w, `{"tag_name":"v0.1.45"}`)
	}))
	defer server.Close()
	setReleaseURLs(t, server.URL, server.URL+"/unused")

	if got := fetchLatestTag(context.Background()); got != "v0.1.45" {
		t.Fatalf("fetchLatestTag() = %q", got)
	}
}

func TestFetchLatestTagFallsBackToLocationHeader(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer api.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "https://github.com/everstacklabs/everstack/releases/tag/v0.1.46")
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	setReleaseURLs(t, api.URL, redirect.URL)

	if got := fetchLatestTag(context.Background()); got != "v0.1.46" {
		t.Fatalf("fetchLatestTag() = %q", got)
	}
}

func TestLatestVersionUsesForegroundLookupWithoutCacheFallback(t *testing.T) {
	setCacheHome(t)
	writeCacheForTest(t, cacheFile{LastChecked: time.Now(), LatestTag: "v9.9.9"})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "api unavailable", http.StatusServiceUnavailable)
	}))
	defer api.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "redirect unavailable", http.StatusBadGateway)
	}))
	defer redirect.Close()
	setReleaseURLs(t, api.URL, redirect.URL)

	got, err := LatestVersion(context.Background())
	if err == nil {
		t.Fatalf("LatestVersion() = %q, nil", got)
	}
	if got != "" || !strings.Contains(err.Error(), "503 Service Unavailable") || !strings.Contains(err.Error(), "502 Bad Gateway") {
		t.Fatalf("LatestVersion() = %q, %v", got, err)
	}
}

func TestLatestVersionUsesDedicatedLongerTimeout(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(50 * time.Millisecond)
		fmt.Fprint(w, `{"tag_name":"v0.1.46"}`)
	}))
	defer api.Close()
	setReleaseURLs(t, api.URL, api.URL+"/unused")

	originalBackground := updateHTTPClient
	originalForeground := foregroundHTTPClient
	updateHTTPClient = &http.Client{Timeout: time.Millisecond}
	foregroundHTTPClient = &http.Client{Timeout: time.Second, CheckRedirect: httpsOnlyRedirect}
	t.Cleanup(func() {
		updateHTTPClient = originalBackground
		foregroundHTTPClient = originalForeground
	})

	got, err := LatestVersion(context.Background())
	if err != nil || got != "v0.1.46" {
		t.Fatalf("LatestVersion() = %q, %v", got, err)
	}
}

func TestLatestVersionRejectsNonHTTPSReleaseRedirect(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer api.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://example.com/releases/tag/v0.1.46")
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	setReleaseURLs(t, api.URL, redirect.URL)

	_, err := LatestVersion(context.Background())
	if err == nil || !strings.Contains(err.Error(), "non-https") {
		t.Fatalf("LatestVersion() error = %v", err)
	}
}

func TestStartReadsFreshCacheAndHintReturnsKnownUpdate(t *testing.T) {
	setCacheHome(t)
	writeCacheForTest(t, cacheFile{LastChecked: time.Now(), LatestTag: "v0.1.46"})

	check := Start("v0.1.45")
	if check == nil {
		t.Fatal("Start returned nil")
	}
	if got := check.Hint(0); got != "A new evs release is available: v0.1.45 -> v0.1.46" {
		t.Fatalf("Hint() = %q", got)
	}
}

func TestStartRecordsFailedRefreshAttempt(t *testing.T) {
	setCacheHome(t)
	writeCacheForTest(t, cacheFile{LastChecked: time.Now().Add(-48 * time.Hour), LatestTag: "v0.1.44"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	setReleaseURLs(t, server.URL, server.URL)
	started := time.Now()

	check := Start("v0.1.45")
	if check == nil {
		t.Fatal("Start returned nil")
	}
	_ = check.Hint(time.Second)
	cache := readCache()
	if cache.LastChecked.Before(started) {
		t.Fatalf("LastChecked = %s, want at or after %s", cache.LastChecked, started)
	}
	if cache.LatestTag != "v0.1.44" {
		t.Fatalf("LatestTag = %q", cache.LatestTag)
	}
}

func TestStartTreatsFutureTimestampAsStale(t *testing.T) {
	setCacheHome(t)
	writeCacheForTest(t, cacheFile{LastChecked: time.Now().Add(24 * time.Hour), LatestTag: "v0.1.44"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"tag_name":"v0.1.46"}`)
	}))
	defer server.Close()
	setReleaseURLs(t, server.URL, server.URL+"/unused")

	check := Start("v0.1.45")
	if got := check.Hint(time.Second); got != "A new evs release is available: v0.1.45 -> v0.1.46" {
		t.Fatalf("Hint() = %q", got)
	}
}

func TestStartDisabledByEnvironment(t *testing.T) {
	t.Setenv("EVS_NO_UPDATE_CHECK", "true")
	if check := Start("v0.1.45"); check != nil {
		t.Fatal("Start returned a check while disabled")
	}
}

func TestUpgradeCommand(t *testing.T) {
	t.Run("Homebrew", func(t *testing.T) {
		got := UpgradeCommand("/opt/homebrew/Cellar/evs/0.1.45/bin/evs")
		if got != "brew upgrade everstacklabs/tap/evs" {
			t.Fatalf("UpgradeCommand() = %q", got)
		}
	})
	t.Run("writable directory", func(t *testing.T) {
		got := UpgradeCommand(filepath.Join(t.TempDir(), "evs"))
		if got != "evs update" {
			t.Fatalf("UpgradeCommand() = %q", got)
		}
	})
	t.Run("unwritable directory", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can write to read-only directories")
		}
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		got := UpgradeCommand(filepath.Join(dir, "evs"))
		want := "curl -fsSL https://get.everstack.ai/install.sh | bash"
		if got != want {
			t.Fatalf("UpgradeCommand() = %q, want %q", got, want)
		}
	})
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

func setReleaseURLs(t *testing.T, apiURL, redirectURL string) {
	t.Helper()
	previousAPI := latestReleaseURL
	previousRedirect := latestReleaseRedirectURL
	latestReleaseURL = apiURL
	latestReleaseRedirectURL = redirectURL
	t.Cleanup(func() {
		latestReleaseURL = previousAPI
		latestReleaseRedirectURL = previousRedirect
	})
}

func setCacheHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	if runtime.GOOS == "windows" {
		t.Setenv("LocalAppData", filepath.Join(home, "AppData", "Local"))
	}
}

func TestCacheDisabledWhenUserCacheDirectoryIsUnavailable(t *testing.T) {
	original := userCacheDir
	userCacheDir = func() (string, error) { return "", errors.New("no cache home") }
	t.Cleanup(func() { userCacheDir = original })

	file, dir := cachePath()
	if file != "" || dir != "" {
		t.Fatalf("cachePath() = %q, %q", file, dir)
	}
	writeCachedLatest("v0.1.46")
	if got := readCache(); got != (cacheFile{}) {
		t.Fatalf("readCache() = %#v", got)
	}
}

func TestReadCacheRequiresSmallRegularFile(t *testing.T) {
	setCacheHome(t)
	file, dir := cachePath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("directory", func(t *testing.T) {
		if err := os.Mkdir(file, 0o755); err != nil {
			t.Fatal(err)
		}
		if got := readCache(); got != (cacheFile{}) {
			t.Fatalf("readCache() = %#v", got)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("oversized", func(t *testing.T) {
		data := fmt.Sprintf(`{"lastChecked":%q,"latestTag":"v9.9.9","padding":%q}`,
			time.Now().Format(time.RFC3339Nano), bytes.Repeat([]byte("x"), cacheFileLimit))
		if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := readCache(); got != (cacheFile{}) {
			t.Fatalf("readCache() = %#v", got)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("symlink", func(t *testing.T) {
		target := filepath.Join(dir, "regular-cache.json")
		if err := os.WriteFile(target, []byte(fmt.Sprintf(`{"lastChecked":%q,"latestTag":"v9.9.9"}`, time.Now().Format(time.RFC3339Nano))), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, file); err != nil {
			t.Fatal(err)
		}
		if got := readCache(); got != (cacheFile{}) {
			t.Fatalf("readCache() = %#v", got)
		}
	})
}

func writeCacheForTest(t *testing.T, cache cacheFile) {
	t.Helper()
	file, dir := cachePath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{"lastChecked":%q,"latestTag":%q}`, cache.LastChecked.Format(time.RFC3339Nano), cache.LatestTag)
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUpgradeCommandDoesNotLeaveProbeFiles(t *testing.T) {
	dir := t.TempDir()
	_ = UpgradeCommand(filepath.Join(dir, "evs"))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".evs-update-") {
			t.Fatalf("probe file remains: %s", entry.Name())
		}
	}
}
