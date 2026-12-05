package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// IssueAccessState is whether an installation can create GitHub issues.
type IssueAccessState string

const (
	AccessReady                   IssueAccessState = "ready"
	AccessAppLacksPermission      IssueAccessState = "app_lacks_permission"
	AccessInstallationNotApproved IssueAccessState = "installation_not_approved"
	// AccessUnavailable: GitHub did not answer, or the App that made the
	// installation is no longer connected.
	AccessUnavailable IssueAccessState = "unavailable"
)

// FallbackSettingsURL is GitHub's installed-apps page, for when a precise
// settings URL cannot be built from what is stored.
const FallbackSettingsURL = "https://github.com/settings/installations"

// IssueAccess is one installation's issue access.
type IssueAccess struct {
	Installation        Installation
	State               IssueAccessState
	AppHasPermission    bool
	InstallationGranted bool
	// FixURL is where the owner can fix a missing permission; empty when
	// ready or when it is not theirs to fix (the shared App).
	FixURL  string
	Message string
	// SharedApp: the installation is of Everstack's shared (legacy) App.
	SharedApp bool
}

// Cache lifetimes. A positive answer is kept 5 minutes; a negative one only
// briefly, so the panel turns ready soon after the owner approves. A forced
// re-check is honored at most every refreshMinInterval per installation.
const (
	accessCacheTTL         = 5 * time.Minute
	accessNegativeCacheTTL = 30 * time.Second
	refreshMinInterval     = 15 * time.Second
	reposCacheTTL          = time.Minute
	appClientTTL           = 10 * time.Minute
	// MaxSelectedRepositories caps one installation repository read.
	MaxSelectedRepositories = 1000
)

type cachedAppInfo struct {
	info  *AppInfo
	err   error
	until time.Time
}

type cachedInstallInfo struct {
	info  *InstallationInfo
	err   error
	until time.Time
}

type cachedRepos struct {
	repos     []Repository
	truncated bool
	until     time.Time
}

type cachedClient struct {
	app       *App
	updatedAt time.Time
	until     time.Time
}

// IssueIntegration is what Issues needs from the GitHub integration: the
// workspace's installations, the App that made each one (chosen by the
// installation's app id, never "the tenant's current App"), live permission
// checks and the installation's selected repositories, with small caches.
// Every method takes the organization id the rows are keyed by and checks
// the installation belongs to it before any cache is consulted.
type IssueIntegration struct {
	store  *Store
	legacy *App
	now    func() time.Time

	mu          sync.Mutex
	clients     map[string]cachedClient // tenant + app id
	apps        map[int64]cachedAppInfo // app id
	installs    map[int64]cachedInstallInfo
	repos       map[int64]cachedRepos
	lastRefresh map[int64]time.Time // installation id
	lastAppRead map[int64]time.Time // app id, forced reads of GET /app
}

// NewIssueIntegration builds the integration over the store and the legacy
// shared App (nil when not configured).
func NewIssueIntegration(store *Store, legacy *App) *IssueIntegration {
	return &IssueIntegration{
		store: store, legacy: legacy, now: time.Now,
		clients:     map[string]cachedClient{},
		apps:        map[int64]cachedAppInfo{},
		installs:    map[int64]cachedInstallInfo{},
		repos:       map[int64]cachedRepos{},
		lastRefresh: map[int64]time.Time{},
		lastAppRead: map[int64]time.Time{},
	}
}

// ErrAppUnavailable: the App that made an installation has no credentials
// here any more (the workspace connected a new App since).
var ErrAppUnavailable = errors.New("github: the GitHub App that made this installation is no longer connected to Everstack")

// Installations lists the organization's active installations.
func (g *IssueIntegration) Installations(ctx context.Context, orgID string) ([]Installation, error) {
	if g == nil || g.store == nil {
		return nil, ErrStoreNotConfigured
	}
	return g.store.ListActiveInstallations(ctx, orgID)
}

// Installation returns the organization's active installation, or
// ErrInstallationNotFound (also for another organization's).
func (g *IssueIntegration) Installation(ctx context.Context, orgID string, installationID int64) (*Installation, error) {
	if g == nil || g.store == nil {
		return nil, ErrStoreNotConfigured
	}
	inst, err := g.store.GetInstallationForTenant(ctx, orgID, installationID)
	if err != nil {
		if errors.Is(err, ErrSchemaNotReady) || errors.Is(err, ErrStoreNotConfigured) {
			return nil, err
		}
		return nil, ErrInstallationNotFound
	}
	return inst, nil
}

// ClientFor returns the API client for the App that made inst: the shared
// App when inst.AppID is its id, else the organization's per-tenant App with
// that same app id. shared says which.
func (g *IssueIntegration) ClientFor(ctx context.Context, orgID string, inst *Installation) (app *App, shared bool, err error) {
	if inst == nil || inst.AppID <= 0 {
		return nil, false, ErrAppUnavailable
	}
	if g.legacy != nil && g.legacy.AppID() == inst.AppID {
		return g.legacy, true, nil
	}
	rec, err := g.store.GetAppForTenantAppID(ctx, orgID, inst.AppID)
	if err != nil {
		if errors.Is(err, ErrGitHubAppNotFound) {
			return nil, false, ErrAppUnavailable
		}
		return nil, false, err
	}
	key := orgID + "\x00" + strconv.FormatInt(rec.AppID, 10)
	now := g.now()
	g.mu.Lock()
	c, ok := g.clients[key]
	g.mu.Unlock()
	// Reuse the client (and its token cache) while the stored App is the
	// same row version.
	if ok && c.updatedAt.Equal(rec.UpdatedAt) && now.Before(c.until) {
		return c.app, false, nil
	}
	client, err := g.store.BuildAppClient(rec)
	if err != nil {
		return nil, false, err
	}
	g.mu.Lock()
	g.clients[key] = cachedClient{app: client, updatedAt: rec.UpdatedAt, until: now.Add(appClientTTL)}
	g.mu.Unlock()
	return client, false, nil
}

// SetNow replaces the clock, for tests.
func (g *IssueIntegration) SetNow(now func() time.Time) { g.now = now }

// mayRefresh reports whether a forced re-check is allowed now under key in
// the given throttle map, and records it.
func (g *IssueIntegration) mayRefresh(m map[int64]time.Time, key int64) bool {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if last, ok := m[key]; ok && now.Sub(last) < refreshMinInterval {
		return false
	}
	m[key] = now
	return true
}

func (g *IssueIntegration) appInfo(ctx context.Context, app *App, refresh bool) (*AppInfo, error) {
	now := g.now()
	g.mu.Lock()
	c, ok := g.apps[app.AppID()]
	g.mu.Unlock()
	if ok && !refresh && now.Before(c.until) {
		return c.info, c.err
	}
	info, err := app.GetApp(ctx)
	if err != nil {
		// A failure is kept briefly too, so a GitHub outage is not asked
		// again on every panel load.
		g.mu.Lock()
		g.apps[app.AppID()] = cachedAppInfo{err: err, until: now.Add(accessNegativeCacheTTL)}
		g.mu.Unlock()
		return nil, err
	}
	ttl := accessCacheTTL
	if info.Permissions["issues"] != "write" {
		ttl = accessNegativeCacheTTL
	}
	g.mu.Lock()
	g.apps[app.AppID()] = cachedAppInfo{info: info, until: now.Add(ttl)}
	g.mu.Unlock()
	return info, nil
}

func (g *IssueIntegration) installInfo(ctx context.Context, app *App, installationID int64, refresh bool) (*InstallationInfo, error) {
	now := g.now()
	g.mu.Lock()
	c, ok := g.installs[installationID]
	g.mu.Unlock()
	if ok && !refresh && now.Before(c.until) && (c.err != nil || c.info.AppID == app.AppID()) {
		return c.info, c.err
	}
	info, err := app.GetInstallationInfo(ctx, installationID)
	if err != nil {
		g.mu.Lock()
		g.installs[installationID] = cachedInstallInfo{err: err, until: now.Add(accessNegativeCacheTTL)}
		g.mu.Unlock()
		return nil, err
	}
	ttl := accessCacheTTL
	if info.Permissions["issues"] != "write" {
		ttl = accessNegativeCacheTTL
	}
	g.mu.Lock()
	g.installs[installationID] = cachedInstallInfo{info: info, until: now.Add(ttl)}
	g.mu.Unlock()
	return info, nil
}

// Access checks one installation of the organization. inst must come from
// Installations or Installation for the same orgID. refresh re-reads GitHub,
// at most every 15 seconds per installation.
func (g *IssueIntegration) Access(ctx context.Context, orgID string, inst Installation, refresh bool) IssueAccess {
	out := IssueAccess{Installation: inst, State: AccessUnavailable}
	app, shared, err := g.ClientFor(ctx, orgID, &inst)
	out.SharedApp = shared
	if err != nil {
		out.Message = "The GitHub App that made this installation is no longer connected to Everstack. Install the workspace's current App on this account."
		if !errors.Is(err, ErrAppUnavailable) {
			out.Message = "Could not load this installation's GitHub App. Try again."
		}
		return out
	}
	// Forced re-reads are throttled per installation, and GET /app per App
	// (one App can have many installations).
	refreshInst := refresh && g.mayRefresh(g.lastRefresh, inst.InstallationID)
	refreshApp := refreshInst && g.mayRefresh(g.lastAppRead, app.AppID())
	info, err := g.appInfo(ctx, app, refreshApp)
	if err != nil {
		out.Message = "GitHub did not answer the permission check. Try again in a minute."
		return out
	}
	out.AppHasPermission = info.Permissions["issues"] == "write"

	granted, live := false, false
	if ii, err := g.installInfo(ctx, app, inst.InstallationID, refreshInst); err == nil {
		granted, live = ii.Permissions["issues"] == "write", true
		if ii.Account.Login != "" && ValidOwner(ii.Account.Login) {
			inst.AccountLogin, inst.AccountType = ii.Account.Login, ii.Account.Type
		}
	}
	if !live {
		// The stored permissions, as the install webhook (or a later
		// new_permissions_accepted) recorded them.
		var perms map[string]string
		if json.Unmarshal(inst.Permissions, &perms) == nil {
			granted = perms["issues"] == "write"
		}
	}
	out.InstallationGranted = granted

	switch {
	case !out.AppHasPermission:
		out.State = AccessAppLacksPermission
		if shared {
			out.Message = "Everstack's shared GitHub App does not request issue access yet. Contact Everstack support, or connect your own GitHub App in Settings, Integrations."
		} else {
			out.FixURL = appPermissionsURL(info)
			out.Message = "The workspace's GitHub App does not request issue access. Its owner adds Issues: read and write under the App's permissions, then the installation approves it."
		}
	case !granted:
		out.State = AccessInstallationNotApproved
		out.FixURL = installationSettingsURL(inst)
		out.Message = "The App requests issue access, but this installation has not approved it yet. An owner of " + displayAccount(inst) + " accepts the new permission on GitHub."
	default:
		out.State = AccessReady
	}
	return out
}

func displayAccount(inst Installation) string {
	if ValidOwner(inst.AccountLogin) {
		return inst.AccountLogin
	}
	return "the GitHub account"
}

// appPermissionsURL is the App's permission settings page:
// /organizations/{owner}/settings/apps/{slug}/permissions for an App an
// organization owns, /settings/apps/{slug}/permissions for a personal one.
// Built from GET /app (slug and owner); unverified against GitHub, so any
// doubt falls back to the installed-apps page.
func appPermissionsURL(info *AppInfo) string {
	slug := strings.TrimSpace(info.Slug)
	if slug == "" || !githubRepoNamePattern.MatchString(slug) {
		return FallbackSettingsURL
	}
	switch info.Owner.Type {
	case "Organization":
		if !ValidOwner(info.Owner.Login) {
			return FallbackSettingsURL
		}
		return "https://github.com/organizations/" + url.PathEscape(info.Owner.Login) + "/settings/apps/" + url.PathEscape(slug) + "/permissions"
	case "User":
		return "https://github.com/settings/apps/" + url.PathEscape(slug) + "/permissions"
	default:
		return FallbackSettingsURL
	}
}

// installationSettingsURL is where an installation's owner reviews and
// accepts its permissions: /organizations/{login}/settings/installations/{id}
// for an organization, /settings/installations/{id} for a user. Built from
// the stored account and id.
func installationSettingsURL(inst Installation) string {
	id := strconv.FormatInt(inst.InstallationID, 10)
	if inst.InstallationID <= 0 {
		return FallbackSettingsURL
	}
	switch inst.AccountType {
	case "Organization":
		if !ValidOwner(inst.AccountLogin) {
			return FallbackSettingsURL
		}
		return "https://github.com/organizations/" + url.PathEscape(inst.AccountLogin) + "/settings/installations/" + id
	case "User":
		return "https://github.com/settings/installations/" + id
	default:
		return FallbackSettingsURL
	}
}

// SelectedRepositories lists the repositories the organization's
// installation has selected, cached a minute.
func (g *IssueIntegration) SelectedRepositories(ctx context.Context, orgID string, inst *Installation) ([]Repository, bool, error) {
	app, _, err := g.ClientFor(ctx, orgID, inst)
	if err != nil {
		return nil, false, err
	}
	now := g.now()
	g.mu.Lock()
	c, ok := g.repos[inst.InstallationID]
	g.mu.Unlock()
	if ok && now.Before(c.until) {
		return c.repos, c.truncated, nil
	}
	repos, truncated, err := app.ListSelectedRepositories(ctx, inst.InstallationID, MaxSelectedRepositories)
	if err != nil {
		return nil, false, err
	}
	g.mu.Lock()
	g.repos[inst.InstallationID] = cachedRepos{repos: repos, truncated: truncated, until: now.Add(reposCacheTTL)}
	g.mu.Unlock()
	return repos, truncated, nil
}

// ErrRepositoryNotSelected: the repository is not one the installation has
// selected (it may still be readable, being public).
var ErrRepositoryNotSelected = errors.New("github: the repository is not one of the installation's selected repositories")

// ErrRepositoryListTruncated: the repository is not among the first
// MaxSelectedRepositories the installation lists, and it lists more, so
// whether it is selected is unknown.
var ErrRepositoryListTruncated = errors.New("github: the installation has more repositories than one read lists")

// SelectedRepository finds owner/name (case-insensitive) among the
// installation's selected repositories.
func (g *IssueIntegration) SelectedRepository(ctx context.Context, orgID string, inst *Installation, fullName string) (*Repository, error) {
	repos, truncated, err := g.SelectedRepositories(ctx, orgID, inst)
	if err != nil {
		return nil, err
	}
	for i := range repos {
		if strings.EqualFold(repos[i].FullName, fullName) {
			r := repos[i]
			return &r, nil
		}
	}
	if truncated {
		return nil, ErrRepositoryListTruncated
	}
	return nil, ErrRepositoryNotSelected
}
