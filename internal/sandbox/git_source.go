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
	"github.com/everstacklabs/everstack/pkg/plans"
)

const privateRepoFeature = "sandbox_private_repo_deploy"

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

func PrivateRepoDeployAllowed(ctx context.Context) bool {
	catalog, err := plans.Embedded()
	if err != nil {
		return false
	}
	return err == nil && ent.Features[privateRepoFeature]
}

// OpenGitHubRepository checks current plan, installation ownership and access
// before each authenticated fetch. tenantID is the verified sandbox owner from
// the request or the owner stored with an already authorized background job.
func (m *SandboxManager) OpenGitHubRepository(ctx context.Context, tenantID, raw string, installationID int64) (*github.RepositoryAccess, error) {
	if installationID == 0 {
		return nil, nil
	}
	owner, repo, err := parseGitHubRepoURL(raw)
	if err != nil {
		return nil, err
	}
	if tenantID == "" || installationID < 0 {
		return nil, github.ErrRepositoryAccess
	}
	key := ""
	if contextkeys.HasVerifiedTenantPrincipal(ctx) {
		if contextkeys.GetTenantID(ctx) != tenantID {
			return nil, github.ErrRepositoryAccess
		}
		key, err = github.AuthorizedTenantID(ctx, "")
		if err != nil {
			return nil, github.ErrRepositoryAccess
		}
	}
	if key == "" || key == tenantID {
		key = m.githubTenantID(ctx, tenantID)
	}
	if m.db == nil {
		return nil, github.ErrRepositoryAccess
	}
	store := github.NewStore(m.db)
	installation, err := store.GetInstallationForTenant(ctx, key, installationID)
	if err != nil || !strings.EqualFold(owner, installation.AccountLogin) {
		return nil, github.ErrRepositoryAccess
	}
	app := m.githubApp
	if app == nil || (installation.AppID != 0 && app.AppID() != installation.AppID) {
		app, _, err = store.LoadAppClientForTenant(ctx, key)
		if err != nil || (installation.AppID != 0 && app.AppID() != installation.AppID) {
			return nil, github.ErrRepositoryAccess
		}
	}
	// A linked public repository can be fetched anonymously even when the
	// tenant cannot use installation credentials.
	if _, err := app.PublicRepository(ctx, owner, repo); err != nil {
		if errors.Is(err, github.ErrRepositoryNotPublic) {
			return nil, ErrPrivateRepoPlan
		}
		return nil, err
	}
	return nil, nil
}

// ValidateGitImport runs at request admission before either creation path
// allocates a sandbox. OpenGitHubRepository repeats authorization at checkout.
func (m *SandboxManager) ValidateGitImport(ctx context.Context, tenantID string, config SandboxConfig) error {
	if err := validGitImport(config.GitRepoURL, config.GitBranch, config.GitInstallationID); err != nil {
		return err
	}
	if config.GitRepoURL != "" && !m.supportsGitImport() {
		return ErrUnsupportedBackend
	}
	access, err := m.OpenGitHubRepository(ctx, tenantID, config.GitRepoURL, config.GitInstallationID)
	access.Close(ctx)
	return err
}

const gitNetworking = `
header=${EVS_GIT_HTTP_HEADER-}
unset EVS_GIT_HTTP_HEADER GIT_CONFIG_PARAMETERS GIT_CONFIG_COUNT GIT_DIR GIT_WORK_TREE GIT_COMMON_DIR GIT_TEMPLATE_DIR
unset GIT_TRACE GIT_TRACE_PACKET GIT_TRACE_CURL GIT_CURL_VERBOSE GIT_TRACE2 GIT_TRACE2_EVENT GIT_TRACE2_PERF
export PATH=/usr/bin:/bin
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0 GIT_ASKPASS=/bin/false
github_git() {
  if [ -n "$header" ]; then
    GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0="http.$url.extraHeader" GIT_CONFIG_VALUE_0="$header" \
      git -c http.followRedirects=false -c credential.helper= "$@"
  else
    git -c http.followRedirects=false -c credential.helper= "$@"
  fi
}
`

func gitExecRequest(access *github.RepositoryAccess, timeout time.Duration, script string, args ...string) ExecRequest {
	command := append([]string{"runuser", "-p", "-u", "sandbox", "--", "/bin/sh", "-ec", script, "git-source"}, args...)
	req := ExecRequest{Command: command, WorkDir: "/workspace", Timeout: timeout, MaxOutputBytes: 8192, SilentLog: true, gitAccess: access}
	if access != nil {
		req.Env = map[string]string{"EVS_GIT_HTTP_HEADER": access.HTTPHeader()}
	}
	return req
}

// GitHubReleaseCheckout initializes a clean checkout so pre-existing local Git
// config cannot influence an authenticated fetch.
func GitHubReleaseCheckout(access *github.RepositoryAccess, dir, url, ref string) ExecRequest {
	return gitExecRequest(access, 90*time.Second, gitNetworking+`
dir=$1
url=$2
ref=$3
parent=$(dirname "$dir")
mkdir -p -- "$parent"
tmp=$(mktemp -d "$parent/.checkout.XXXXXXXX")
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
git init -q --template=
github_git fetch -q --depth=1 -- "$url" "$ref"
unset header
git checkout -q --detach FETCH_HEAD
rm -rf -- "$dir"
cd /workspace
mv -T -- "$tmp" "$dir"
git -C "$dir" rev-parse HEAD`, dir, url, ref)
}

// execWithGitCredentialGuard is shared by caller-supplied exec and Git import.
func (m *SandboxManager) execWithGitCredentialGuard(ctx context.Context, id string, req ExecRequest) (*ExecResult, error) {
	_, hasGitHeader := req.Env["EVS_GIT_HTTP_HEADER"]
	if (req.gitAccess != nil || hasGitHeader) && !SupportsGuestGitCheckout(m.BackendName()) {
		return nil, ErrUnsupportedBackend
	}
	return req.ScrubGitExec(m.backend.Exec(ctx, id, req))
}

// ScrubGitExec removes credentials from the results before recording a guest
// command or exposing its output to a caller.
func (req ExecRequest) ScrubGitExec(result *ExecResult, err error) (*ExecResult, error) {
	if req.gitAccess == nil {
		return result, err
	}
	if err != nil || result == nil {
		return nil, errors.New("authenticated Git command could not be executed")
	}
	sanitized := *result
	sanitized.Stdout = req.gitAccess.Redact(result.Stdout)
	sanitized.Stderr = req.gitAccess.Redact(result.Stderr)
	return &sanitized, nil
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

func guestGitCloneRequest(access *github.RepositoryAccess, url, branch string, maxMB int) ExecRequest {
	return gitExecRequest(access, 90*time.Second, gitNetworking+gitCloneScript+`
tmp=$(mktemp -d /workspace/.evs-git-import.XXXXXXXX)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
if [ -e /workspace/repo ] || [ -L /workspace/repo ]; then
  test "$(git -C /workspace/repo config --local --get remote.origin.url)" = "$1"
  if [ -n "$2" ]; then
    test "$(git -C /workspace/repo symbolic-ref --short HEAD)" = "$2"
  fi
  git -C /workspace/repo rev-parse HEAD
  exit 0
fi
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
	req := guestGitCloneRequest(access, url, config.GitBranch, envInt("EVS_SANDBOX_GIT_MAX_REPO_MB", 500))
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
