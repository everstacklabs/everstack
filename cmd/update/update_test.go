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
	"runtime"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
)

const testTargetVersion = "v0.1.46"

type releaseFixture struct {
	asset       []byte
	sums        string
	contentSize int64
}

func TestUpdateReplacesExecutableAndCleansTemporaryFiles(t *testing.T) {
	original := []byte("original binary\n")
	path := prepareExecutable(t, original)
	server := newReleaseServer(t, validFixture(t, testTargetVersion))
	setCommandDependencies(t, path, server.URL)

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
			setCommandDependencies(t, path, server.URL)

			_, _, err := execute(t, "--version", testTargetVersion)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
			if got := readFile(t, path); !bytes.Equal(got, original) {
				t.Fatalf("original changed after failure: %q", got)
			}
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
	setCommandDependencies(t, path, "http://example.invalid")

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
			setCommandDependencies(t, path, "http://example.invalid")
			if tt.prepare != nil {
				tt.prepare(t, path)
			}
			_, _, err := execute(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestUpdateReportsUpToDate(t *testing.T) {
	path := prepareExecutable(t, []byte("original\n"))
	setCommandDependencies(t, path, "http://example.invalid")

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
	setCommandDependencies(t, path, "http://example.invalid")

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
	setCommandDependencies(t, path, server.URL)

	_, _, err := execute(t, "--version", "v0.1.44")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("downgrade error = %v", err)
	}
	if got := readFile(t, path); string(got) != "original\n" {
		t.Fatalf("executable changed without confirmation: %q", got)
	}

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
	setCommandDependencies(t, path, server.URL)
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
	setCommandDependencies(t, path, "http://example.invalid")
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
	setCommandDependencies(t, path, "http://example.invalid")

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
	root := &cobra.Command{Use: "evs"}
	cmdutil.AddGlobalFlags(root)
	root.AddCommand(New())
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

func setCommandDependencies(t *testing.T, path, baseURL string) {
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
	editionCurrent = func() string { return "ce" }
	executable = func() (string, error) { return path, nil }
	evalSymlinks = func(value string) (string, error) { return value, nil }
	currentVersion = func() string { return "v0.1.45" }
	currentReleaseVersion = func() (string, bool) { return "v0.1.45", true }
	latestVersion = func(context.Context) (string, error) { return testTargetVersion, nil }
	runtimeGOOS = "darwin"
	runtimeGOARCH = "arm64"
	releaseDownloadBaseURL = baseURL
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
	})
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
			_, _ = w.Write(fixture.asset)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func assetName() string {
	return "everstack-" + runtimeGOOS + "-" + runtimeGOARCH + ".gz"
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestFixtureRunsOnSupportedTestHost(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("shell fixture requires a Unix host")
	}
}
