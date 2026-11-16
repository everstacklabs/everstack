// Package update implements secure in-place updates for Community Edition.
package update

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/everstacklabs/everstack/cmd/build"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/edition"
	"github.com/everstacklabs/everstack/internal/updatecheck"
	"github.com/spf13/cobra"
	"golang.org/x/mod/semver"
)

const (
	minSafeVersion   = "v0.1.25"
	maxChecksumsSize = 64 << 10
)

var (
	maxCompressedSize      int64 = 200 << 20
	maxBinarySize          int64 = 1 << 30
	downloadTempDir              = ""
	releaseDownloadBaseURL       = "https://github.com/everstacklabs/everstack/releases/download"
	editionCurrent               = edition.Current
	executable                   = os.Executable
	evalSymlinks                 = filepath.EvalSymlinks
	currentVersion               = build.Version
	currentReleaseVersion        = build.ReleaseVersion
	latestVersion                = updatecheck.LatestVersion
	runtimeGOOS                  = runtime.GOOS
	runtimeGOARCH                = runtime.GOARCH
	releaseVersionPattern        = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	sumsHTTPClient               = &http.Client{Timeout: 30 * time.Second, CheckRedirect: httpsOnlyRedirect}
	downloadHTTPClient           = &http.Client{Timeout: 10 * time.Minute, CheckRedirect: httpsOnlyRedirect}
)

type options struct {
	version string
	check   bool
}

type checkResult struct {
	CurrentVersion  string `json:"current_version" yaml:"current_version"`
	LatestVersion   string `json:"latest_version" yaml:"latest_version"`
	UpdateAvailable bool   `json:"update_available" yaml:"update_available"`
}

type updateResult struct {
	PreviousVersion string `json:"previous_version" yaml:"previous_version"`
	Version         string `json:"version" yaml:"version"`
	Path            string `json:"path" yaml:"path"`
	Updated         bool   `json:"updated" yaml:"updated"`
}

// New creates the evs update command.
func New() *cobra.Command {
	opts := options{}
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update evs to the latest release",
		Long: "Update evs by replacing the running binary in place with a release build from GitHub after verifying its SHA256 checksum.\n\n" +
			"Homebrew installations should use `brew upgrade everstacklabs/tap/evs`. This command never asks for administrator rights.",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			cmd.SetContext(ctx)
			return run(cmd, opts)
		},
	}
	cmd.Flags().StringVar(&opts.version, "version", "", "release version to install (vX.Y.Z)")
	cmd.Flags().BoolVar(&opts.check, "check", false, "check whether an update is available without changing the binary")
	return cmd
}

func run(cmd *cobra.Command, opts options) error {
	if currentEdition := editionCurrent(); currentEdition != "ce" {
		return fmt.Errorf("evs update only replaces Community Edition release builds and this is an %s build, so update it the way it was installed", currentEdition)
	}
	currentDisplay := currentVersion()
	current, currentIsRelease := currentReleaseVersion()
	if !currentIsRelease {
		return fmt.Errorf("this is a development build (%s); install a release with: curl -fsSL https://get.everstack.ai/install.sh | bash", currentDisplay)
	}

	resolvedPath, err := resolveExecutable()
	if err != nil {
		return err
	}
	if strings.Contains(filepath.ToSlash(resolvedPath), "/Cellar/") {
		return errors.New("evs was installed with Homebrew; run `brew upgrade everstacklabs/tap/evs`")
	}
	if !supportedPlatform(runtimeGOOS, runtimeGOARCH) {
		return fmt.Errorf("no release build for %s/%s", runtimeGOOS, runtimeGOARCH)
	}

	target, err := resolveTarget(cmd.Context(), opts.version)
	if err != nil {
		return err
	}
	if !validReleaseVersion(target) {
		return fmt.Errorf("release version %q must match vX.Y.Z", target)
	}
	if semver.Compare(target, minSafeVersion) < 0 {
		return fmt.Errorf("release version %s must be %s or newer", target, minSafeVersion)
	}

	comparison := semver.Compare(target, current)
	updateAvailable := comparison > 0
	if opts.check {
		return printCheck(cmd, checkResult{
			CurrentVersion:  current,
			LatestVersion:   target,
			UpdateAvailable: updateAvailable,
		})
	}
	if target == current || (opts.version == "" && comparison < 0) {
		result := updateResult{PreviousVersion: current, Version: current, Path: resolvedPath, Updated: false}
		if printed, err := cmdutil.PrintStructured(cmd, result); printed {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "evs %s is up to date.\n", current)
		return nil
	}
	if comparison < 0 && !cmdutil.Confirm(cmd, fmt.Sprintf("Downgrade evs from %s to %s?", current, target)) {
		return fmt.Errorf("evs downgrade from %s to %s cancelled; pass --yes to confirm the downgrade", current, target)
	}

	if err := verifyDirectoryWritable(resolvedPath); err != nil {
		return err
	}

	asset := fmt.Sprintf("everstack-%s-%s.gz", runtimeGOOS, runtimeGOARCH)
	base := strings.TrimRight(releaseDownloadBaseURL, "/") + "/" + target
	expectedHash, err := downloadExpectedHash(cmd.Context(), base+"/SHA256SUMS.txt", asset)
	if err != nil {
		return err
	}

	fmt.Fprintf(cmd.ErrOrStderr(), "Downloading evs %s for %s/%s...\n", target, runtimeGOOS, runtimeGOARCH)
	archive, actualHash, err := downloadArchive(cmd.Context(), base+"/"+asset)
	if archive != nil {
		archivePath := archive.Name()
		defer func() {
			_ = archive.Close()
			_ = os.Remove(archivePath)
		}()
	}
	if err != nil {
		return err
	}
	if actualHash != expectedHash {
		return fmt.Errorf("checksum mismatch for %s: expected %s, got %s", asset, expectedHash, actualHash)
	}
	fmt.Fprintln(cmd.ErrOrStderr(), "Checksum verified.")

	candidatePath, err := decompressCandidate(archive, filepath.Dir(resolvedPath))
	if candidatePath != "" {
		defer os.Remove(candidatePath)
	}
	if err != nil {
		return err
	}
	if err := verifyCandidate(cmd.Context(), candidatePath, target); err != nil {
		return err
	}
	if err := os.Rename(candidatePath, resolvedPath); err != nil {
		return fmt.Errorf("replace %s: %w", resolvedPath, err)
	}
	if err := syncDirectory(filepath.Dir(resolvedPath)); err != nil {
		return fmt.Errorf("sync replacement directory: %w", err)
	}

	result := updateResult{PreviousVersion: current, Version: target, Path: resolvedPath, Updated: true}
	if printed, err := cmdutil.PrintStructured(cmd, result); printed {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Updated evs %s -> %s (%s)\n", current, target, resolvedPath)
	return nil
}

func resolveExecutable() (string, error) {
	path, err := executable()
	if err != nil {
		return "", fmt.Errorf("resolve running evs binary: %w", err)
	}
	path, err = evalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve running evs binary %s: %w", path, err)
	}
	return path, nil
}

func supportedPlatform(goos, goarch string) bool {
	return (goos == "darwin" || goos == "linux") && (goarch == "amd64" || goarch == "arm64")
}

func validReleaseVersion(version string) bool {
	return releaseVersionPattern.MatchString(version)
}

func resolveTarget(ctx context.Context, requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	version, err := latestVersion(ctx)
	if err != nil {
		return "", fmt.Errorf("find latest evs release: %w", err)
	}
	return version, nil
}

func printCheck(cmd *cobra.Command, result checkResult) error {
	if printed, err := cmdutil.PrintStructured(cmd, result); printed {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "Current version: %s\n", result.CurrentVersion)
	fmt.Fprintf(cmd.OutOrStdout(), "Latest version: %s\n", result.LatestVersion)
	fmt.Fprintf(cmd.OutOrStdout(), "Update available: %t\n", result.UpdateAvailable)
	return nil
}

func verifyDirectoryWritable(path string) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".evs-update-*")
	if err == nil {
		name := file.Name()
		closeErr := file.Close()
		removeErr := os.Remove(name)
		if closeErr != nil {
			err = closeErr
		} else if removeErr != nil {
			err = removeErr
		}
	}
	if err != nil {
		return fmt.Errorf("cannot replace %s: %s is not writable by you. Install a per-user copy instead: curl -fsSL https://get.everstack.ai/install.sh | bash", path, dir)
	}
	return nil
}

func downloadExpectedHash(ctx context.Context, url, asset string) (string, error) {
	resp, err := get(ctx, sumsHTTPClient, url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := readLimited(resp.Body, maxChecksumsSize, "SHA256SUMS.txt exceeds 64 KiB")
	if err != nil {
		return "", err
	}

	var matches []string
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != asset {
			continue
		}
		matches = append(matches, fields[0])
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("SHA256SUMS.txt does not contain %s", asset)
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("SHA256SUMS.txt contains multiple entries for %s", asset)
	}
	hash := strings.ToLower(matches[0])
	decoded, err := hex.DecodeString(hash)
	if err != nil || len(decoded) != sha256.Size || len(hash) != sha256.Size*2 {
		return "", fmt.Errorf("invalid SHA256 hash for %s", asset)
	}
	return hash, nil
}

func downloadArchive(ctx context.Context, url string) (file *os.File, hash string, err error) {
	resp, err := get(ctx, downloadHTTPClient, url)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.ContentLength > maxCompressedSize {
		return nil, "", errors.New("release archive exceeds 200 MiB")
	}

	file, err = os.CreateTemp(downloadTempDir, ".evs-update-*")
	if err != nil {
		return nil, "", fmt.Errorf("create archive temporary file: %w", err)
	}
	path := file.Name()
	defer func() {
		if err != nil {
			_ = file.Close()
			_ = os.Remove(path)
			file = nil
		}
	}()

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), io.LimitReader(resp.Body, maxCompressedSize+1))
	if copyErr != nil {
		return file, "", fmt.Errorf("download %s: %w", url, copyErr)
	}
	if written > maxCompressedSize {
		return file, "", errors.New("release archive exceeds 200 MiB")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return file, "", fmt.Errorf("rewind release archive: %w", err)
	}
	return file, hex.EncodeToString(hasher.Sum(nil)), nil
}

func decompressCandidate(archive *os.File, targetDir string) (path string, err error) {
	if archive == nil {
		return "", errors.New("release archive is not open")
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind release archive: %w", err)
	}
	zr, err := gzip.NewReader(archive)
	if err != nil {
		return "", fmt.Errorf("open release gzip: %w", err)
	}
	defer zr.Close()

	file, err := os.CreateTemp(targetDir, ".evs-update-*")
	if err != nil {
		return "", fmt.Errorf("create replacement temporary file: %w", err)
	}
	path = file.Name()
	defer func() {
		if closeErr := file.Close(); err == nil && closeErr != nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}()

	written, copyErr := io.Copy(file, io.LimitReader(zr, maxBinarySize+1))
	if copyErr != nil {
		return path, fmt.Errorf("decompress release archive: %w", copyErr)
	}
	if written > maxBinarySize {
		return path, errors.New("decompressed release binary exceeds 1 GiB")
	}
	if err := file.Chmod(0o755); err != nil {
		return path, fmt.Errorf("make replacement executable: %w", err)
	}
	if err := file.Sync(); err != nil {
		return path, fmt.Errorf("sync replacement executable: %w", err)
	}
	return path, nil
}

func syncDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	defer directory.Close()
	if err := directory.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		return err
	}
	return nil
}

func verifyCandidate(ctx context.Context, path, target string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, "--version")
	command.Env = appendWithoutUpdateCheck(os.Environ())
	stdout, err := command.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return errors.New("replacement version check timed out after 30s")
		}
		return fmt.Errorf("run replacement version check: %w", err)
	}
	got := strings.TrimSpace(string(stdout))
	if got != target {
		return fmt.Errorf("replacement reported version %q, expected %q", got, target)
	}
	return nil
}

func appendWithoutUpdateCheck(env []string) []string {
	filtered := make([]string, 0, len(env)+1)
	for _, item := range env {
		if !strings.HasPrefix(item, "EVS_NO_UPDATE_CHECK=") {
			filtered = append(filtered, item)
		}
	}
	return append(filtered, "EVS_NO_UPDATE_CHECK=1")
}

func get(ctx context.Context, client *http.Client, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", url, err)
	}
	req.Header.Set("User-Agent", "evs-update")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("request %s: %s", url, resp.Status)
	}
	return resp, nil
}

func httpsOnlyRedirect(req *http.Request, _ []*http.Request) error {
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return fmt.Errorf("refuse non-https redirect to %s", req.URL.String())
	}
	return nil
}

func readLimited(reader io.Reader, limit int64, tooLargeMessage string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New(tooLargeMessage)
	}
	return data, nil
}
