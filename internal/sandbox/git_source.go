package sandbox

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

var (
	ErrPrivateRepoPlan = errors.New("private GitHub repositories require the Build plan or higher")
	ErrGitSource       = errors.New("provide a GitHub repository URL or owner/repo and a valid branch or ref")
	ErrGitImportFailed = errors.New("sandbox Git import failed")

	githubRepo = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9_.-]*)/([A-Za-z0-9][A-Za-z0-9_.-]*)$`)
	gitSHA     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func parseGitHubRepoURL(raw string) (owner, repo string, err error) {
	path := strings.TrimPrefix(strings.TrimSpace(raw), "https://github.com/")
	match := githubRepo.FindStringSubmatch(strings.TrimSuffix(path, ".git"))
	if match == nil {
		return "", "", ErrGitSource
	}
	return match[1], match[2], nil
}

func GitHubCloneURL(raw string) (string, error) {
	owner, repo, err := parseGitHubRepoURL(raw)
	if err != nil {
		return "", err
	}
	return "https://github.com/" + owner + "/" + repo + ".git", nil
}

func validGitImport(repo, branch string, installationID int64) error {
	if repo == "" {
		if installationID != 0 {
			return ErrGitSource
		}
		return nil
	}
	if _, _, err := parseGitHubRepoURL(repo); err != nil {
		return err
	}
	if installationID < 0 || strings.ContainsAny(branch, "\x00\r\n") {
		return ErrGitSource
	}
	return nil
}

// PrivateRepoPolicy reports whether tenantID's plan allows authenticated
// (private) repository fetches. tenantID is the verified sandbox owner.
type PrivateRepoPolicy func(ctx context.Context, tenantID string) bool

// SetPrivateRepoPolicy sets the plan check for private repository fetches.
// Call it during startup, before the manager serves requests. Without a
// policy, only public repositories can be fetched.
func (m *SandboxManager) SetPrivateRepoPolicy(policy PrivateRepoPolicy) {
	m.privateRepoPolicy = policy
}

func (m *SandboxManager) privateRepoDeployAllowed(ctx context.Context, tenantID string) bool {
	return m.privateRepoPolicy != nil && m.privateRepoPolicy(ctx, tenantID)
}

// OpenGitHubRepository checks current plan, installation ownership and access
// before each authenticated fetch. tenantID is the verified sandbox owner from
// the request or the owner stored with an already authorized background job.
func (m *SandboxManager) OpenGitHubRepository(ctx context.Context, tenantID, raw string, installationID int64) (*github.RepositoryAccess, error) {
	access, _, err := m.openGitHubRepository(ctx, tenantID, raw, installationID, false, false)
	return access, err
}

func (m *SandboxManager) openGitHubRepository(ctx context.Context, tenantID, raw string, installationID int64, includeMetadata, verifyPublicAccess bool) (*github.RepositoryAccess, *github.Repository, error) {
	if installationID == 0 {
		return nil, nil, nil
	}
	owner, repo, err := parseGitHubRepoURL(raw)
	if err != nil {
		return nil, nil, err
	}
	if tenantID == "" || installationID < 0 {
		return nil, nil, github.ErrRepositoryAccess
	}
	key := ""
	if contextkeys.HasVerifiedTenantPrincipal(ctx) {
		if contextkeys.GetTenantID(ctx) != tenantID {
			return nil, nil, github.ErrRepositoryAccess
		}
		key, err = github.AuthorizedTenantID(ctx, "")
		if err != nil {
			return nil, nil, github.ErrRepositoryAccess
		}
	}
	if key == "" || key == tenantID {
		key = m.githubTenantID(ctx, tenantID)
	}
	if m.db == nil {
		return nil, nil, github.ErrRepositoryAccess
	}
	store := github.NewStore(m.db)
	installation, err := store.GetInstallationForTenant(ctx, key, installationID)
	if err != nil || !strings.EqualFold(owner, installation.AccountLogin) {
		return nil, nil, github.ErrRepositoryAccess
	}
	app := m.githubApp
	if app == nil || (installation.AppID != 0 && app.AppID() != installation.AppID) {
		app, _, err = store.LoadAppClientForTenant(ctx, key)
		if err != nil || (installation.AppID != 0 && app.AppID() != installation.AppID) {
			return nil, nil, github.ErrRepositoryAccess
		}
	}
	if m.privateRepoDeployAllowed(ctx, tenantID) {
		access, err := app.OpenRepository(ctx, installationID, owner, repo)
		if err != nil || !includeMetadata {
			return access, nil, err
		}
		info, err := access.Repository(ctx)
		if err != nil {
			access.Close(ctx)
			return nil, nil, err
		}
		return access, info, nil
	}
	// A linked public repository can be fetched anonymously even when the
	// tenant cannot use installation credentials.
	info, err := app.PublicRepository(ctx, owner, repo)
	if err != nil {
		if errors.Is(err, github.ErrRepositoryNotPublic) {
			return nil, nil, ErrPrivateRepoPlan
		}
		return nil, nil, err
	}
	if verifyPublicAccess {
		access, err := app.OpenRepository(ctx, installationID, owner, repo)
		access.Close(ctx)
		if err != nil {
			return nil, nil, err
		}
	}
	return nil, info, nil
}

// ValidateGitImport runs at request admission before either creation path
// allocates a sandbox. OpenGitHubRepository repeats authorization at checkout.
func (m *SandboxManager) ValidateGitImport(ctx context.Context, tenantID string, config SandboxConfig) error {
	return m.validateGitImport(ctx, tenantID, config, false)
}

// ValidateLinkedGitImport also confirms the installation includes a public
// repository. The eventual public checkout can still proceed anonymously.
func (m *SandboxManager) ValidateLinkedGitImport(ctx context.Context, tenantID string, config SandboxConfig) error {
	return m.validateGitImport(ctx, tenantID, config, true)
}

func (m *SandboxManager) validateGitImport(ctx context.Context, tenantID string, config SandboxConfig, verifyPublicAccess bool) error {
	if err := validGitImport(config.GitRepoURL, config.GitBranch, config.GitInstallationID); err != nil {
		return err
	}
	if config.GitRepoURL != "" && !m.supportsGitImport() {
		return ErrUnsupportedBackend
	}
	access, _, err := m.openGitHubRepository(ctx, tenantID, config.GitRepoURL, config.GitInstallationID, false, verifyPublicAccess)
	access.Close(ctx)
	return err
}

const gitEnvironment = `
unset GIT_CONFIG_PARAMETERS GIT_CONFIG_COUNT GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_TEMPLATE_DIR
unset GIT_TRACE GIT_TRACE_PACKET GIT_TRACE_CURL GIT_CURL_VERBOSE GIT_TRACE2 GIT_TRACE2_EVENT GIT_TRACE2_PERF
export PATH=/usr/bin:/bin
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0 GIT_ASKPASS=/bin/false
`

const anonymousGit = gitEnvironment + `
github_git() {
  git -c http.followRedirects=false -c credential.helper= "$@"
}
`

// This script is used only by host-side processes.
const gitNetworking = gitEnvironment + `
header=${EVS_GIT_HTTP_HEADER-}
unset EVS_GIT_HTTP_HEADER
github_git() {
  if [ -n "$header" ]; then
    GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="http.$url.extraHeader" GIT_CONFIG_VALUE_0="$header" \
      git -c http.followRedirects=false -c credential.helper= "$@"
  else
    git -c http.followRedirects=false -c credential.helper= "$@"
  fi
}
`

func gitExecRequest(script string, args ...string) ExecRequest {
	command := append([]string{"runuser", "-u", "sandbox", "--", "/bin/sh", "-ec", script, "git-source"}, args...)
	return ExecRequest{Command: command, WorkDir: "/workspace", Timeout: 90 * time.Second, MaxOutputBytes: 8192, SilentLog: true}
}

const gitFetch = `
fetch_release() {
  url=$1
  ref=$2
  git init -q --template=
  github_git fetch -q --depth=1 -- "$url" "$ref"
  unset header
  git checkout -q --detach FETCH_HEAD
}
`

// GitHubReleaseCheckout initializes a clean anonymous checkout.
func GitHubReleaseCheckout(dir, url, ref string) ExecRequest {
	return gitExecRequest(anonymousGit+gitFetch+`
dir=$1
parent=$(dirname "$dir")
mkdir -p -- "$parent"
tmp=$(mktemp -d "$parent/.checkout.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
fetch_release "$2" "$3"
rm -rf -- "$dir"
cd /workspace
mv -T -- "$tmp" "$dir"
git -C "$dir" rev-parse HEAD`, dir, url, ref)
}

// execWithGitCredentialGuard is shared by caller-supplied exec and Git import.
func (m *SandboxManager) execWithGitCredentialGuard(ctx context.Context, id string, req ExecRequest) (*ExecResult, error) {
	if _, hasGitHeader := req.Env["EVS_GIT_HTTP_HEADER"]; hasGitHeader && !SupportsGuestGitCheckout(m.BackendName()) {
		return nil, ErrUnsupportedBackend
	}
	return m.backend.Exec(ctx, id, req)
}

func gitCommandResult(result *ExecResult, err error) (string, error) {
	if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut {
		return "", fmt.Errorf("%w: check repository access, branch, network policy and clone size", ErrGitImportFailed)
	}
	sha := strings.TrimSpace(result.Stdout)
	if !gitSHA.MatchString(sha) {
		return "", ErrGitImportFailed
	}
	return sha, nil
}

// The network command runs with auth in its environment only. Checkout can
// run filters, so it runs separately after removing the header.
const gitCloneScript = `
clone_repo() {
  dest=$1
  url=$2
  branch=$3
  if [ -n "$branch" ]; then
    github_git clone -q --no-checkout --template= --depth=1 --single-branch --branch "$branch" -- "$url" "$dest"
  else
    github_git clone -q --no-checkout --template= --depth=1 -- "$url" "$dest"
  fi
  unset header
  git -C "$dest" reset -q --hard HEAD
}
`

// SupportsGuestGitCheckout reports which guest exec transports send the environment separately from command arguments.
func SupportsGuestGitCheckout(backend string) bool {
	return backend == "firecracker" || backend == "firecracker-agent"
}

const readExistingGitImport = `
existing_import() {
  if [ -e /workspace/repo ] || [ -L /workspace/repo ]; then
    test "$(git -C /workspace/repo config --local --get remote.origin.url)" = "$1"
    if [ -n "$2" ]; then
      test "$(git -C /workspace/repo symbolic-ref --short HEAD)" = "$2"
    fi
    git -C /workspace/repo rev-parse HEAD
    exit 0
  fi
}
`

func guestGitCloneRequest(url, branch string, maxMB int) ExecRequest {
	return gitExecRequest(anonymousGit+gitCloneScript+readExistingGitImport+`
existing_import "$1" "$2"
tmp=$(mktemp -d /workspace/.evs-git-import.XXXXXXXX)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
clone_repo "$tmp/repo" "$1" "$2"
size=$(du -sb "$tmp/repo")
size=${size%%[!0-9]*}
test "$size" -le "$3"
mv -T -- "$tmp/repo" /workspace/repo
git -C /workspace/repo rev-parse HEAD`, url, branch, fmt.Sprint(int64(maxMB)*1024*1024))
}

func (m *SandboxManager) cloneRepoInGuest(ctx context.Context, id string, config InstanceConfig) (string, error) {
	if !SupportsGuestGitCheckout(m.BackendName()) {
		return "", ErrUnsupportedBackend
	}
	url, err := GitHubCloneURL(config.GitRepoURL)
	if err != nil {
		return "", err
	}
	access, err := m.OpenGitHubRepository(ctx, config.TenantID, config.GitRepoURL, config.GitInstallationID)
	if err != nil {
		return "", err
	}
	defer access.Close(ctx)
	if access != nil {
		req := gitExecRequest(gitEnvironment+readExistingGitImport+`
existing_import "$1" "$2"
printf '%s' missing`, url, config.GitBranch)
		result, err := m.execWithGitCredentialGuard(ctx, id, req)
		if err != nil || result == nil || result.ExitCode != 0 || result.TimedOut || result.Stdout != "missing" {
			return gitCommandResult(result, err)
		}
		return m.copyAuthenticatedCheckout(ctx, config.TenantID, id, "/workspace/repo", url, config.GitBranch, access, false, nil)
	}
	req := guestGitCloneRequest(url, config.GitBranch, envInt("EVS_SANDBOX_GIT_MAX_REPO_MB", defaultGitMaxRepoMB))
	result, err := m.execWithGitCredentialGuard(ctx, id, req)
	return gitCommandResult(result, err)
}

func (m *SandboxManager) cleanupFailedGitImport(ctx context.Context, id string, cause error) error {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if err := m.backend.Destroy(cleanupCtx, id); err != nil {
		return fmt.Errorf("%w: could not confirm removal after Git import failed", ErrCreateOutcomeUnknown)
	}
	if errors.Is(cause, ErrGitImportFailed) {
		return cause
	}
	return fmt.Errorf("%w: %w", ErrGitImportFailed, cause)
}
