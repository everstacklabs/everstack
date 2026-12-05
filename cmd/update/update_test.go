package update

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
)

const testTargetVersion = "v0.1.46"

type releaseFixture struct {
	asset       []byte
	sums        string
	contentSize int64
	stream      bool
}

func TestUpdateReplacesExecutableAndCleansTemporaryFiles(t *testing.T) {
	for _, host := range []struct{ os, arch string }{{"linux", "amd64"}, {"darwin", "arm64"}} {
		t.Run(host.os+"/"+host.arch, func(t *testing.T) {
			previousOS, previousArch := runtimeGOOS, runtimeGOARCH
			runtimeGOOS, runtimeGOARCH = host.os, host.arch
			t.Cleanup(func() { runtimeGOOS, runtimeGOARCH = previousOS, previousArch })

			original := []byte("original binary\n")
			path := prepareExecutable(t, original)
			server := newReleaseServer(t, validFixture(t, testTargetVersion))
			_ = setCommandDependencies(t, path, server.URL)

			stdout, stderr, err := execute(t, "--version", testTargetVersion)
			if err != nil {
				t.Fatalf("update failed: %v\nstderr: %s", err, stderr)
			}
			if got := readFile(t, path); bytes.Equal(got, original) || !bytes.Contains(got, []byte(testTargetVersion)) {
				t.Fatalf("executable was not replaced with fixture: %q", got)
			}
			if !strings.Contains(stdout, "Updated evs v0.1.45 -> v0.1.46 ("+path+")") {
				t.Fatalf("stdout = %q", stdout)
			}
			if !strings.Contains(stderr, "Downloading evs v0.1.46 for darwin/arm64...") || !strings.Contains(stderr, "Checksum verified.") {
				t.Fatalf("stderr = %q", stderr)
			}
			matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".evs-update-*"))
			if err != nil {
				t.Fatal(err)
			}
			if len(matches) != 0 {
				t.Fatalf("temporary files remain: %v", matches)
			}

		})
	}
}

func TestDownloadArchiveRejectsStreamBeyondCapWithoutContentLength(t *testing.T) {
	originalCap := maxCompressedSize
	originalTempDir := downloadTempDir
	maxCompressedSize = 32
	downloadTempDir = t.TempDir()
	t.Cleanup(func() {
		maxCompressedSize = originalCap
		downloadTempDir = originalTempDir
	})
	server := newReleaseServer(t, releaseFixture{asset: bytes.Repeat([]byte("x"), int(maxCompressedSize+1)), stream: true})

	archive, _, err := downloadArchive(context.Background(), server.URL+"/"+assetName())
	if archive != nil {
		_ = archive.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "exceeds 200 MiB") {
		t.Fatalf("downloadArchive() error = %v", err)
	}
	assertDirectoryHasNoUpdateFiles(t, downloadTempDir)
}

func TestDecompressCandidateEnforcesExpandedSizeCap(t *testing.T) {
	originalCap := maxBinarySize
	originalTempDir := downloadTempDir
	maxBinarySize = 8
	downloadTempDir = t.TempDir()
	t.Cleanup(func() {
		maxBinarySize = originalCap
		downloadTempDir = originalTempDir
	})
	server := newReleaseServer(t, validFixture(t, testTargetVersion))
	archive, _, err := downloadArchive(context.Background(), server.URL+"/"+assetName())
	if err != nil {
		t.Fatal(err)
	}
	archiveName := archive.Name()
	defer func() {
		_ = archive.Close()
		_ = os.Remove(archiveName)
	}()
	installDir := t.TempDir()

	candidate, err := decompressCandidate(archive, installDir)
	if candidate != "" {
		defer os.Remove(candidate)
	}
	if err == nil || !strings.Contains(err.Error(), "exceeds 1 GiB") {
		t.Fatalf("decompressCandidate() error = %v", err)
	}
	assertDirectoryHasNoUpdateFiles(t, installDir)
}

func TestDecompressCandidateUsesHashedOpenArchive(t *testing.T) {
	originalTempDir := downloadTempDir
	downloadTempDir = t.TempDir()
	t.Cleanup(func() { downloadTempDir = originalTempDir })
	server := newReleaseServer(t, validFixture(t, testTargetVersion))
	archive, _, err := downloadArchive(context.Background(), server.URL+"/"+assetName())
	if err != nil {
		t.Fatal(err)
	}
	archiveName := archive.Name()
	defer func() {
		_ = archive.Close()
		_ = os.Remove(archiveName)
	}()
	if err := os.Remove(archiveName); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archiveName, []byte("replacement path contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	installDir := t.TempDir()

	candidate, err := decompressCandidate(archive, installDir)
	if err != nil {
		t.Fatalf("decompressCandidate() failed after path replacement: %v", err)
	}
	defer os.Remove(candidate)
	if got := string(readFile(t, candidate)); !strings.Contains(got, testTargetVersion) {
		t.Fatalf("candidate = %q", got)
	}
}

func TestReleaseDownloadsRejectNonHTTPSRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:1/SHA256SUMS.txt")
		w.WriteHeader(http.StatusFound)
	}))
	defer server.Close()

	_, err := downloadExpectedHash(context.Background(), server.URL, assetName())
	if err == nil || !strings.Contains(err.Error(), "non-https") {
		t.Fatalf("downloadExpectedHash() error = %v", err)
	}
}

func TestUpdateCancellationCleansTemporaryFiles(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  *%s\n", strings.Repeat("0", 64), assetName())
		case assetName():
			_, _ = io.WriteString(w, "partial archive")
			w.(http.Flusher).Flush()
			close(started)
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	path := prepareExecutable(t, []byte("original\n"))
	downloadDir := setCommandDependencies(t, path, server.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		deadline := time.NewTimer(time.Second)
		ticker := time.NewTicker(time.Millisecond)
		defer deadline.Stop()
		defer ticker.Stop()
		for {
			select {
			case <-deadline.C:
				cancel()
				return
			case <-ticker.C:
				matches, _ := filepath.Glob(filepath.Join(downloadDir, ".evs-update-*"))
				if len(matches) > 0 {
					cancel()
					return
				}
			}
		}
	}()

	_, _, err := executeContext(t, ctx, "--version", testTargetVersion)
	if err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("cancelled update error = %v", err)
	}
	if got := readFile(t, path); string(got) != "original\n" {
		t.Fatalf("executable changed after cancellation: %q", got)
	}
	assertNoUpdateTemporaryFiles(t, path, downloadDir)
}

func TestUpdateFailuresLeaveExecutableUntouched(t *testing.T) {
	valid := validFixture(t, testTargetVersion)
	tests := []struct {
		name    string
		fixture releaseFixture
		want    string
	}{
		{
			name: "checksum mismatch",
			fixture: releaseFixture{
				asset: valid.asset,
				sums:  strings.Repeat("0", 64) + "  " + assetName() + "\n",
			},
			want: "checksum mismatch",
		},
		{
			name:    "asset missing from sums",
			fixture: releaseFixture{asset: valid.asset, sums: strings.Repeat("0", 64) + "  another-file.gz\n"},
			want:    "does not contain",
		},
		{
			name: "asset listed twice",
			fixture: releaseFixture{
				asset: valid.asset,
				sums:  valid.sums + valid.sums,
			},
			want: "multiple entries",
		},
		{
			name:    "compressed size cap",
			fixture: releaseFixture{asset: valid.asset, sums: valid.sums, contentSize: maxCompressedSize + 1},
			want:    "exceeds 200 MiB",
		},
		{
			name:    "wrong version from candidate",
			fixture: validFixture(t, "v9.9.9"),
			want:    "reported version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original := []byte("original binary\n")
			path := prepareExecutable(t, original)
			server := newReleaseServer(t, tt.fixture)
			downloadDir := setCommandDependencies(t, path, server.URL)

			_, _, err := execute(t, "--version", testTargetVersion)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
			if got := readFile(t, path); !bytes.Equal(got, original) {
				t.Fatalf("original changed after failure: %q", got)
			}
			assertNoUpdateTemporaryFiles(t, path, downloadDir)
		})
	}
}

func TestUpdateRejectsUnwritableDirectoryWithInstallerHint(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to read-only directories")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "evs")
	if err := os.WriteFile(path, []byte("original\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	downloadDir := setCommandDependencies(t, path, "http://example.invalid")

	_, _, err := execute(t, "--version", testTargetVersion)
	if err == nil {
		t.Fatal("expected an unwritable directory error")
	}
	want := "Install a per-user copy instead: curl -fsSL https://get.everstack.ai/install.sh | bash"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "sudo") {
		t.Fatalf("error suggests forbidden privilege escalation: %q", err)
	}
	assertNoUpdateTemporaryFiles(t, path, downloadDir)
}

func TestUpdatePreflightRefusals(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, path string)
		args    []string
		want    string
	}{
		{
			name: "homebrew install",
			prepare: func(t *testing.T, _ string) {
				evalSymlinks = func(string) (string, error) { return "/opt/homebrew/Cellar/evs/0.1.45/bin/evs", nil }
			},
			args: []string{"--version", testTargetVersion},
			want: "evs was installed with Homebrew; run `brew upgrade everstacklabs/tap/evs`",
		},
		{
			name: "enterprise edition",
			prepare: func(t *testing.T, _ string) {
				editionCurrent = func() string { return "ee" }
			},
			args: []string{"--version", testTargetVersion},
			want: "evs update only replaces Community Edition release builds and this is an ee build",
		},
		{
			name: "development current version",
			prepare: func(t *testing.T, _ string) {
				currentVersion = func() string { return "development-a1b2c3d" }
				currentReleaseVersion = func() (string, bool) { return "", false }
			},
			args: []string{"--version", testTargetVersion},
			want: "this is a development build (development-a1b2c3d); install a release with: curl -fsSL https://get.everstack.ai/install.sh | bash",
		},
		{
			name: "version below safety floor",
			args: []string{"--version", "v0.1.24"},
			want: "must be v0.1.25 or newer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := prepareExecutable(t, []byte("original\n"))
			downloadDir := setCommandDependencies(t, path, "http://example.invalid")
			if tt.prepare != nil {
				tt.prepare(t, path)
			}
			_, _, err := execute(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
			assertNoUpdateTemporaryFiles(t, path, downloadDir)
		})
	}
}

func TestUpdateReportsUpToDate(t *testing.T) {
	path := prepareExecutable(t, []byte("original\n"))
	_ = setCommandDependencies(t, path, "http://example.invalid")

	stdout, _, err := execute(t, "--version", "v0.1.45")
	if err != nil {
		t.Fatal(err)
	}
	if stdout != "evs v0.1.45 is up to date.\n" {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUpdateReportsUpToDateAsJSON(t *testing.T) {
	path := prepareExecutable(t, []byte("original\n"))
	_ = setCommandDependencies(t, path, "http://example.invalid")

	stdout, stderr, err := execute(t, "--version", "v0.1.45", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	var got updateResult
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", stdout, err)
	}
	want := updateResult{PreviousVersion: "v0.1.45", Version: "v0.1.45", Path: path, Updated: false}
	if got != want {
		t.Fatalf("result = %#v, want %#v", got, want)
	}
}

func TestUpdateRequiresConfirmationForExplicitDowngrade(t *testing.T) {
	path := prepareExecutable(t, []byte("original\n"))
	server := newReleaseServer(t, validFixture(t, "v0.1.44"))
	downloadDir := setCommandDependencies(t, path, server.URL)

	_, _, err := execute(t, "--version", "v0.1.44")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("downgrade error = %v", err)
	}
	if got := readFile(t, path); string(got) != "original\n" {
		t.Fatalf("executable changed without confirmation: %q", got)
	}
	assertNoUpdateTemporaryFiles(t, path, downloadDir)

	stdout, _, err := execute(t, "--yes", "--version", "v0.1.44")
	if err != nil {
		t.Fatalf("confirmed downgrade failed: %v", err)
	}
	if !strings.Contains(stdout, "Updated evs v0.1.45 -> v0.1.44") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUpdateUsesLatestVersionWithoutVersionFlag(t *testing.T) {
	path := prepareExecutable(t, []byte("original\n"))
	server := newReleaseServer(t, validFixture(t, testTargetVersion))
	_ = setCommandDependencies(t, path, server.URL)
	latestVersion = func(context.Context) (string, error) { return testTargetVersion, nil }

	stdout, _, err := execute(t)
	if err != nil {
		t.Fatalf("latest update failed: %v", err)
	}
	if !strings.Contains(stdout, "Updated evs v0.1.45 -> v0.1.46") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestUpdateNeverDowngradesToOlderLatestVersion(t *testing.T) {
	path := prepareExecutable(t, []byte("original\n"))
	_ = setCommandDependencies(t, path, "http://example.invalid")
	latestVersion = func(context.Context) (string, error) { return "v0.1.44", nil }

	stdout, _, err := execute(t)
	if err != nil {
		t.Fatalf("older latest check failed: %v", err)
	}
	if stdout != "evs v0.1.45 is up to date.\n" {
		t.Fatalf("stdout = %q", stdout)
	}
	if got := readFile(t, path); string(got) != "original\n" {
		t.Fatalf("executable was downgraded: %q", got)
	}
}

func TestUpdateCheckJSON(t *testing.T) {
	path := prepareExecutable(t, []byte("original\n"))
	_ = setCommandDependencies(t, path, "http://example.invalid")

	stdout, stderr, err := execute(t, "--check", "--version", testTargetVersion, "-o", "json")
	if err != nil {
		t.Fatalf("check failed: %v", err)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("invalid JSON %q: %v", stdout, err)
	}
	want := map[string]any{
		"current_version":  "v0.1.45",
		"latest_version":   testTargetVersion,
		"update_available": true,
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("JSON = %#v, want %#v", got, want)
	}
}

func TestMinimumSafeVersionMatchesInstaller(t *testing.T) {
	data, err := os.ReadFile("../../build/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	want := `MIN_SAFE_VERSION="` + minSafeVersion + `"`
	for _, line := range strings.Split(string(data), "\n") {
		if line == want {
			return
		}
	}
	t.Fatalf("build/install.sh does not contain %q", want)
}

func execute(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	return executeContext(t, context.Background(), args...)
}

func executeContext(t *testing.T, ctx context.Context, args ...string) (string, string, error) {
	t.Helper()
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
	root.SetContext(ctx)
	var stdout, stderr strings.Builder
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(append([]string{"update"}, args...))
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

func prepareExecutable(t *testing.T, contents []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "evs")
	if err := os.WriteFile(path, contents, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func setCommandDependencies(t *testing.T, path, baseURL string) string {
	t.Helper()
	previousEdition := editionCurrent
	previousExecutable := executable
	previousEvalSymlinks := evalSymlinks
	previousCurrentVersion := currentVersion
	previousCurrentReleaseVersion := currentReleaseVersion
	previousLatestVersion := latestVersion
	previousGOOS := runtimeGOOS
	previousGOARCH := runtimeGOARCH
	previousBaseURL := releaseDownloadBaseURL
	previousDownloadTempDir := downloadTempDir
	temporaryDownloadDir := t.TempDir()
	editionCurrent = func() string { return "ce" }
	executable = func() (string, error) { return path, nil }
	evalSymlinks = func(value string) (string, error) { return value, nil }
	currentVersion = func() string { return "v0.1.45" }
	currentReleaseVersion = func() (string, bool) { return "v0.1.45", true }
	latestVersion = func(context.Context) (string, error) { return testTargetVersion, nil }
	runtimeGOOS = "darwin"
	runtimeGOARCH = "arm64"
	releaseDownloadBaseURL = baseURL
	downloadTempDir = temporaryDownloadDir
	t.Cleanup(func() {
		editionCurrent = previousEdition
		executable = previousExecutable
		evalSymlinks = previousEvalSymlinks
		currentVersion = previousCurrentVersion
		currentReleaseVersion = previousCurrentReleaseVersion
		latestVersion = previousLatestVersion
		runtimeGOOS = previousGOOS
		runtimeGOARCH = previousGOARCH
		releaseDownloadBaseURL = previousBaseURL
		downloadTempDir = previousDownloadTempDir
	})
	return temporaryDownloadDir
}

func validFixture(t *testing.T, printedVersion string) releaseFixture {
	t.Helper()
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	script := "#!/bin/sh\nprintf '%s\\n' '" + printedVersion + "'\n"
	if _, err := io.WriteString(zw, script); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(compressed.Bytes())
	return releaseFixture{
		asset: compressed.Bytes(),
		sums:  hex.EncodeToString(hash[:]) + "  *" + assetName() + "\n",
	}
}

func newReleaseServer(t *testing.T, fixture releaseFixture) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch filepath.Base(r.URL.Path) {
		case "SHA256SUMS.txt":
			_, _ = io.WriteString(w, fixture.sums)
		case assetName():
			if fixture.contentSize > 0 {
				w.Header().Set("Content-Length", fmt.Sprint(fixture.contentSize))
			}
			if fixture.stream {
				w.(http.Flusher).Flush()
			}
			_, _ = w.Write(fixture.asset)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func assetName() string {
	// Fixtures are built before setCommandDependencies overrides the platform.
	// Match that explicit test target rather than the machine running the test.
	return "everstack-darwin-arm64.gz"
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func assertNoUpdateTemporaryFiles(t *testing.T, installPath, downloadDir string) {
	t.Helper()
	assertDirectoryHasNoUpdateFiles(t, filepath.Dir(installPath))
	assertDirectoryHasNoUpdateFiles(t, downloadDir)
}

func assertDirectoryHasNoUpdateFiles(t *testing.T, dir string) {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".evs-update-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("temporary files remain in %s: %v", dir, matches)
	}
}
