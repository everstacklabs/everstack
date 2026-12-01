package issues

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/github"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// GitHubErrorKind says how the RPC layer reports a GitHubError.
type GitHubErrorKind int

const (
	GitHubErrInvalid GitHubErrorKind = iota + 1
	GitHubErrNotFound
	GitHubErrPermissionDenied
	GitHubErrFailedPrecondition
	GitHubErrUnavailable
	GitHubErrInternal
)

// GitHubError is a GitHub write or read failure whose text is safe to show.
type GitHubError struct {
	Kind GitHubErrorKind
	Msg  string
}

func (e *GitHubError) Error() string { return e.Msg }

func ghErr(kind GitHubErrorKind, msg string) error { return &GitHubError{Kind: kind, Msg: msg} }

var (
	errGitHubNotConfigured = ghErr(GitHubErrFailedPrecondition, "GitHub is not set up on this gateway")
	errGitHubNoInstall     = ghErr(GitHubErrNotFound, "no such GitHub installation in this workspace")
	errGitHubNotInstalled  = ghErr(GitHubErrFailedPrecondition, "install the GitHub App on the repository's account first (Settings, Integrations)")
	errGitHubNotSelected   = ghErr(GitHubErrPermissionDenied, "that repository is not one this workspace's GitHub installation has selected; add it to the installation on GitHub first")
	errGitHubPublic        = ghErr(GitHubErrFailedPrecondition, "this repository is public, so anyone can read the issue; confirm to post it there")
	errGitHubUnavailable   = ghErr(GitHubErrUnavailable, "GitHub did not answer; try again in a minute")
	errGitHubItemNotFound  = ghErr(GitHubErrNotFound, "GitHub has no issue or pull request at that URL that the App can read")
	errGitHubTitleEmpty    = ghErr(GitHubErrInvalid, "the title is empty")
	errGitHubListTruncated = ghErr(GitHubErrFailedPrecondition, "this installation has more than 1,000 repositories and Everstack checks the first 1,000 only; that repository is not among them")
	errGitHubRepoInvalid   = ghErr(GitHubErrInvalid, "the repository must be owner/name")
)

// githubLinkRefresh is how often the detail read re-reads a link.
const githubLinkRefresh = 5 * time.Minute

// githubRefreshBudget bounds the link refresh one detail read waits for.
const githubRefreshBudget = 3 * time.Second

// GitHubService creates and links GitHub issues for Everstack issues. Links
// are keyed by the issues tenant (the request's tenant); installations by
// the organization that owns it, which on a managed instance is the
// instance's organization.
type GitHubService struct {
	svc        *Service
	gh         *github.IssueIntegration
	consoleURL string
	// instanceOrg maps a managed instance id to its organization when the
	// request context does not say (NewInstanceOrgResolver). Nil maps every
	// id to itself.
	instanceOrg github.TenantKeyResolver
	now         func() time.Time

	mu       sync.Mutex
	attempts map[string]time.Time // link id -> last refresh attempt
}

// NewGitHubService wires the GitHub side of Issues. consoleURL is the
// console's public base URL; an unusable one (empty, localhost) leaves the
// link back out of issue bodies.
func NewGitHubService(svc *Service, gh *github.IssueIntegration, consoleURL string, instanceOrg github.TenantKeyResolver) *GitHubService {
	return &GitHubService{
		svc: svc, gh: gh, consoleURL: NormalizeConsoleURL(consoleURL), instanceOrg: instanceOrg,
		now: time.Now, attempts: map[string]time.Time{},
	}
}

// SetNow replaces the clock, for tests.
func (g *GitHubService) SetNow(now func() time.Time) { g.now = now }

// ConsoleLinkAvailable reports whether issue bodies link back to Everstack.
func (g *GitHubService) ConsoleLinkAvailable() bool { return g != nil && g.consoleURL != "" }

// org resolves the organization GitHub rows are keyed by, from the
// authenticated principal only (github.AuthorizedTenantID), then, on a
// managed instance whose context does not name its organization, through
// the instance resolver.
func (g *GitHubService) org(ctx context.Context) (string, error) {
	org, err := github.AuthorizedTenantID(ctx, "")
	if err != nil {
		return "", ghErr(GitHubErrPermissionDenied, "tenant not authorized for this caller")
	}
	if principal := strings.TrimSpace(contextkeys.GetTenantID(ctx)); org == principal && g.instanceOrg != nil {
		if resolved := strings.TrimSpace(g.instanceOrg(ctx, principal)); resolved != "" {
			org = resolved
		}
	}
	return org, nil
}

func (g *GitHubService) ready() error {
	if g == nil || g.gh == nil {
		return errGitHubNotConfigured
	}
	return nil
}

// AccessResult is the workspace's GitHub issue access.
type AccessResult struct {
	// Overall is ready when any installation is ready, else the first
	// installation's state; NotInstalled is set without installations.
	Overall       github.IssueAccessState
	NotInstalled  bool
	Installations []github.IssueAccess
}

// Access checks every active installation of the caller's organization.
func (g *GitHubService) Access(ctx context.Context, refresh bool) (AccessResult, error) {
	if g == nil || g.gh == nil {
		return AccessResult{NotInstalled: true}, nil
	}
	org, err := g.org(ctx)
	if err != nil {
		return AccessResult{}, err
	}
	insts, err := g.gh.Installations(ctx, org)
	if err != nil {
		if errors.Is(err, github.ErrSchemaNotReady) || errors.Is(err, github.ErrStoreNotConfigured) {
			return AccessResult{NotInstalled: true}, nil
		}
		return AccessResult{}, err
	}
	if len(insts) == 0 {
		return AccessResult{NotInstalled: true}, nil
	}
	out := AccessResult{}
	for _, inst := range insts {
		a := g.gh.Access(ctx, org, inst, refresh)
		out.Installations = append(out.Installations, a)
		if a.State == github.AccessReady {
			out.Overall = github.AccessReady
		}
	}
	if out.Overall == "" {
		out.Overall = out.Installations[0].State
	}
	return out, nil
}

// clientError is what a caller sees when an installation's App or its
// repositories cannot be reached: the one case with something to do about
// it (the App is no longer connected) gets its message; anything else is
// logged and reported generically.
func clientError(installationID int64, err error) error {
	if errors.Is(err, github.ErrAppUnavailable) {
		return ghErr(GitHubErrFailedPrecondition, github.ErrAppUnavailable.Error()[len("github: "):])
	}
	logger.WithFields("installation_id", installationID, "error", err.Error()).Warn("issues: GitHub request failed")
	return errGitHubUnavailable
}

// requireIssue refuses a fingerprint the workspace has no issue for: no
// stored triage state and no event in the retention.
func (g *GitHubService) requireIssue(ctx context.Context, tenantID, fingerprint string) error {
	ok, err := g.svc.issueExists(ctx, tenantID, fingerprint)
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("issues: issue lookup failed")
		return ghErr(GitHubErrUnavailable, "the issue could not be read; try again")
	}
	if !ok {
		return ghErr(GitHubErrNotFound, "no such issue in this workspace")
	}
	return nil
}

func (g *GitHubService) installation(ctx context.Context, org string, id int64) (*github.Installation, error) {
	inst, err := g.gh.Installation(ctx, org, id)
	if err != nil {
		if errors.Is(err, github.ErrInstallationNotFound) {
			return nil, errGitHubNoInstall
		}
		return nil, err
	}
	return inst, nil
}

// Repositories lists the repositories an installation of the caller's
// organization has selected.
func (g *GitHubService) Repositories(ctx context.Context, installationID int64) ([]github.Repository, bool, error) {
	if err := g.ready(); err != nil {
		return nil, false, err
	}
	org, err := g.org(ctx)
	if err != nil {
		return nil, false, err
	}
	inst, err := g.installation(ctx, org, installationID)
	if err != nil {
		return nil, false, err
	}
	repos, truncated, err := g.gh.SelectedRepositories(ctx, org, inst)
	if err != nil {
		return nil, false, clientError(installationID, err)
	}
	return repos, truncated, nil
}

// Preview returns the default title and body for a GitHub issue about
// fingerprint.
func (g *GitHubService) Preview(ctx context.Context, tenantID, fingerprint string) (title, body string, err error) {
	if err := validFingerprint(fingerprint); err != nil {
		return "", "", err
	}
	in, err := g.svc.githubSummary(ctx, tenantID, fingerprint, time.Time{})
	if err != nil {
		return "", "", err
	}
	in.ConsoleURL = g.consoleURL
	return DefaultGitHubTitle(in.Message, in.Title, in.Signature), BuildGitHubIssueBody(in), nil
}

// githubSummary reads what the default body says: the issue's identity and
// its last 24 hours.
func (s *Service) githubSummary(ctx context.Context, tenantID, fingerprint string, now time.Time) (GitHubBodyInput, error) {
	in := GitHubBodyInput{Fingerprint: fingerprint}
	if s.ch == nil || s.ch.conn == nil {
		return in, ghErr(GitHubErrFailedPrecondition, "issue data is not available on this gateway")
	}
	if now.IsZero() {
		now = s.now().UTC()
	}
	from, retention := now.Add(-24*time.Hour), s.retentionStart()
	agg, err := s.ch.GetIssue(ctx, tenantID, fingerprint, from, now, retention)
	if err != nil {
		return in, err
	}
	if agg != nil {
		in.Events24h = agg.Count
	} else if agg, err = s.ch.GetIssue(ctx, tenantID, fingerprint, retention, now, retention); err != nil {
		return in, err
	}
	if agg != nil {
		in.Signature, in.Title, in.Category = agg.Signature, agg.Title, agg.Category
		in.Provider, in.Model = agg.Provider, agg.Model
		in.FirstSeen, in.LastSeen, in.SampleTraceIDs = agg.FirstSeen, agg.LastSeen, agg.SampleTraceIDs
		if ev, err := s.ch.LatestEvent(ctx, tenantID, fingerprint, retention, now); err == nil && ev != nil {
			in.Message = ev.Message
		}
	} else if st, err := s.pg.GetState(ctx, tenantID, fingerprint); err == nil && st != nil {
		in.Signature, in.Title = st.Signature, st.Title
	} else {
		return in, ghErr(GitHubErrNotFound, "no such issue in the last 30 days")
	}
	if users, _, err := s.ch.AffectedUsers(ctx, tenantID, fingerprint, from, now); err == nil {
		in.Users24h = users
	}
	return in, nil
}

// consoleLinkShields finds the server's own console links in a body (issue
// and trace links under the console URL), which FinalizeGitHubBody keeps
// intact.
func (g *GitHubService) consoleLinkShields(body string) []string {
	if g.consoleURL == "" {
		return nil
	}
	re := regexp.MustCompile(regexp.QuoteMeta(g.consoleURL) +
		`/observability/(?:issues/[0-9a-f]{2,16}|traces\?live=false&range=30d&trace=[0-9a-f]{8,64})`)
	return re.FindAllString(body, -1)
}

// CreateParams are a CreateGitHubIssue request.
type CreateParams struct {
	Fingerprint    string
	InstallationID int64
	Repository     string
	Title          string
	Body           string
	ConfirmPublic  bool
}

func (g *GitHubService) actor(ctx context.Context, tenantID string, caller Caller) IssueActivity {
	return g.svc.activityActor(ctx, tenantID, caller)
}

// Create opens a GitHub issue in one of the installation's selected
// repositories and links it. The caller's authorization (a signed-in user
// above viewer) is checked by the RPC layer; a caller without a user is
// refused here too.
func (g *GitHubService) Create(ctx context.Context, tenantID string, caller Caller, p CreateParams) (*GitHubLink, error) {
	if caller.UserID == "" {
		return nil, ErrNoUser
	}
	if err := g.ready(); err != nil {
		return nil, err
	}
	if err := validFingerprint(p.Fingerprint); err != nil {
		return nil, err
	}
	if _, _, err := github.SplitFullName(p.Repository); err != nil {
		return nil, errGitHubRepoInvalid
	}
	if err := g.requireIssue(ctx, tenantID, p.Fingerprint); err != nil {
		return nil, err
	}
	// Refuse at the cap before creating anything on GitHub; the insert
	// checks again under the issue's lock.
	if n, err := g.svc.pg.CountGitHubLinks(ctx, tenantID, p.Fingerprint); err != nil {
		return nil, err
	} else if n >= MaxGitHubLinksPerIssue {
		return nil, ghErr(GitHubErrFailedPrecondition, ErrGitHubLinkLimit.Error())
	}
	org, err := g.org(ctx)
	if err != nil {
		return nil, err
	}
	inst, err := g.installation(ctx, org, p.InstallationID)
	if err != nil {
		return nil, err
	}
	if a := g.gh.Access(ctx, org, *inst, false); a.State != github.AccessReady {
		msg := a.Message
		if msg == "" {
			msg = "this GitHub installation cannot create issues yet"
		}
		return nil, ghErr(GitHubErrFailedPrecondition, msg)
	}
	repo, err := g.gh.SelectedRepository(ctx, org, inst, p.Repository)
	if err != nil {
		if errors.Is(err, github.ErrRepositoryListTruncated) {
			return nil, errGitHubListTruncated
		}
		if errors.Is(err, github.ErrRepositoryNotSelected) {
			return nil, errGitHubNotSelected
		}
		logger.WithFields("installation_id", inst.InstallationID, "error", err.Error()).Warn("issues: GitHub repositories could not be read")
		return nil, errGitHubUnavailable
	}
	if !repo.Private && !p.ConfirmPublic {
		return nil, errGitHubPublic
	}
	// The API path uses GitHub's own name for the repository, never the
	// client's string.
	owner, name, err := github.SplitFullName(repo.FullName)
	if err != nil {
		return nil, errGitHubRepoInvalid
	}

	title, body := strings.TrimSpace(p.Title), strings.TrimSpace(p.Body)
	// The summary gives the defaults and the server's own ids to keep
	// intact when an edited body is scrubbed again.
	in, sumErr := g.svc.githubSummary(ctx, tenantID, p.Fingerprint, time.Time{})
	in.ConsoleURL = g.consoleURL
	if title == "" || body == "" {
		if sumErr != nil {
			return nil, sumErr
		}
		if title == "" {
			title = DefaultGitHubTitle(in.Message, in.Title, in.Signature)
		}
		if body == "" {
			body = BuildGitHubIssueBody(in)
		}
	}
	// An edited title or body is scrubbed again: the console sends what the
	// user typed, which may now carry a credential.
	if title = NormalizeGitHubTitle(title); title == "" {
		return nil, errGitHubTitleEmpty
	}
	shields := g.consoleLinkShields(body)
	if sumErr == nil {
		shields = append(shields, in.ShieldedLinks()...)
	}
	body = FinalizeGitHubBody(body, shields)

	app, _, err := g.gh.ClientFor(ctx, org, inst)
	if err != nil {
		return nil, clientError(inst.InstallationID, err)
	}
	created, err := app.CreateIssue(ctx, inst.InstallationID, owner, name, title, body)
	if err != nil {
		switch github.StatusOf(err) {
		case http.StatusForbidden, http.StatusNotFound, http.StatusGone:
			return nil, ghErr(GitHubErrFailedPrecondition, "GitHub refused to create the issue: the App needs issue access to this repository, and the repository must have issues turned on")
		case http.StatusUnprocessableEntity:
			return nil, ghErr(GitHubErrInvalid, "GitHub rejected the issue's title or body")
		}
		logger.WithFields("installation_id", inst.InstallationID, "error", err.Error()).Warn("issues: GitHub issue create failed")
		return nil, errGitHubUnavailable
	}
	link := GitHubLink{
		TenantID: tenantID, Fingerprint: p.Fingerprint, InstallationID: inst.InstallationID, AppID: inst.AppID,
		RepositoryID: repo.ID, RepositoryFullName: repo.FullName, IssueID: created.ID, Number: created.Number,
		Kind: GitHubKindIssue, URL: GitHubItemURL(repo.FullName, GitHubKindIssue, created.Number),
		Title: created.Title, State: GitHubStateOpen, StateReason: created.StateReason, CreatedBy: caller.UserID,
	}
	if created.State == "closed" {
		link.State = GitHubStateClosed
	}
	out, _, err := g.svc.pg.InsertGitHubLink(ctx, link, ActionGitHubCreated, g.actor(ctx, tenantID, caller))
	if err != nil {
		logger.WithFields("installation_id", inst.InstallationID, "error", err.Error()).Error("issues: GitHub issue created but not linked")
		if errors.Is(err, ErrGitHubLinkLimit) {
			return nil, ghErr(GitHubErrFailedPrecondition, "the GitHub issue was created at "+link.URL+" but this issue already has 20 links, so it was not linked")
		}
		return nil, ghErr(GitHubErrInternal, "the GitHub issue was created at "+link.URL+" but could not be linked; link it with Link existing")
	}
	return out, nil
}

// itemState is a link's state from a read of the item.
func itemState(it *github.IssueRef, merged bool) (kind, state, reason string) {
	kind, state = GitHubKindIssue, GitHubStateOpen
	if it.PullRequest != nil {
		kind = GitHubKindPullRequest
	}
	if it.State == "closed" {
		state = GitHubStateClosed
		if kind == GitHubKindPullRequest && merged {
			state = GitHubStateMerged
		}
	}
	if kind == GitHubKindIssue {
		reason = strings.TrimSpace(it.StateReason)
		if len(reason) > 32 {
			reason = ""
		}
	}
	return kind, state, reason
}

// readItem reads issue or pull request number through the API and works out
// its kind and state. A closed pull request is read again for whether it was
// merged when the issues API does not say.
func readItem(ctx context.Context, app *github.App, installationID int64, owner, name string, number int) (*github.IssueRef, string, string, string, error) {
	it, err := app.GetIssue(ctx, installationID, owner, name, number)
	if err != nil {
		return nil, "", "", "", err
	}
	merged := false
	if it.PullRequest != nil {
		merged = it.PullRequest.MergedAt != nil
		if it.State == "closed" && !merged {
			if pr, err := app.GetPullRequest(ctx, installationID, owner, name, number); err == nil {
				merged = pr.Merged || pr.MergedAt != nil
			}
		}
	}
	kind, state, reason := itemState(it, merged)
	return it, kind, state, reason, nil
}

// Link links an existing GitHub issue or pull request, by URL, in a
// repository one of the organization's installations has selected. It is
// verified by reading it through the API; the URL itself is never fetched.
// already is true when the issue had the link.
func (g *GitHubService) Link(ctx context.Context, tenantID string, caller Caller, fingerprint, rawURL string) (link *GitHubLink, already bool, err error) {
	if caller.UserID == "" {
		return nil, false, ErrNoUser
	}
	if err := g.ready(); err != nil {
		return nil, false, err
	}
	if err := validFingerprint(fingerprint); err != nil {
		return nil, false, err
	}
	ref, err := ParseGitHubURL(rawURL)
	if err != nil {
		return nil, false, err
	}
	if err := g.requireIssue(ctx, tenantID, fingerprint); err != nil {
		return nil, false, err
	}
	org, err := g.org(ctx)
	if err != nil {
		return nil, false, err
	}
	insts, err := g.gh.Installations(ctx, org)
	if err != nil || len(insts) == 0 {
		return nil, false, errGitHubNotInstalled
	}
	var (
		inst      *github.Installation
		repo      *github.Repository
		failed    bool
		listing   bool
		truncated bool
	)
	for i := range insts {
		r, err := g.gh.SelectedRepository(ctx, org, &insts[i], ref.FullName())
		if err == nil {
			inst, repo = &insts[i], r
			break
		}
		switch {
		case errors.Is(err, github.ErrRepositoryListTruncated):
			listing, truncated = true, true
		case errors.Is(err, github.ErrRepositoryNotSelected):
			listing = true
		default:
			failed = true
		}
	}
	if repo == nil {
		switch {
		case failed && !listing:
			return nil, false, errGitHubUnavailable
		case truncated:
			return nil, false, errGitHubListTruncated
		}
		return nil, false, errGitHubNotSelected
	}
	owner, name, err := github.SplitFullName(repo.FullName)
	if err != nil {
		return nil, false, errGitHubRepoInvalid
	}
	app, _, err := g.gh.ClientFor(ctx, org, inst)
	if err != nil {
		return nil, false, clientError(inst.InstallationID, err)
	}
	it, kind, state, reason, err := readItem(ctx, app, inst.InstallationID, owner, name, ref.Number)
	if err != nil {
		switch github.StatusOf(err) {
		case http.StatusNotFound, http.StatusGone:
			return nil, false, errGitHubItemNotFound
		case http.StatusForbidden, http.StatusUnauthorized:
			return nil, false, ghErr(GitHubErrFailedPrecondition, "the GitHub App cannot read issues in this repository; grant it issue access")
		}
		logger.WithFields("installation_id", inst.InstallationID, "error", err.Error()).Warn("issues: GitHub item read failed")
		return nil, false, errGitHubUnavailable
	}
	l := GitHubLink{
		TenantID: tenantID, Fingerprint: fingerprint, InstallationID: inst.InstallationID, AppID: inst.AppID,
		RepositoryID: repo.ID, RepositoryFullName: repo.FullName, IssueID: it.ID, Number: it.Number,
		Kind: kind, URL: GitHubItemURL(repo.FullName, kind, it.Number),
		Title: it.Title, State: state, StateReason: reason, CreatedBy: caller.UserID,
	}
	out, created, err := g.svc.pg.InsertGitHubLink(ctx, l, ActionGitHubLinked, g.actor(ctx, tenantID, caller))
	if err != nil {
		if errors.Is(err, ErrGitHubLinkLimit) {
			return nil, false, ghErr(GitHubErrFailedPrecondition, ErrGitHubLinkLimit.Error())
		}
		return nil, false, err
	}
	return out, !created, nil
}

// Unlink removes a link in the tenant. The GitHub item is left alone.
func (g *GitHubService) Unlink(ctx context.Context, tenantID string, caller Caller, id string) error {
	if caller.UserID == "" {
		return ErrNoUser
	}
	if g == nil || g.svc == nil {
		return errGitHubNotConfigured
	}
	if _, err := g.svc.pg.DeleteGitHubLink(ctx, tenantID, strings.TrimSpace(id), g.actor(ctx, tenantID, caller)); err != nil {
		if errors.Is(err, ErrGitHubLinkNotFound) {
			return ghErr(GitHubErrNotFound, ErrGitHubLinkNotFound.Error())
		}
		return err
	}
	return nil
}

// DetailLinks returns an issue's links for the detail read, first
// re-reading from GitHub any not read in the last 5 minutes (each link at
// most once per 5 minutes, failures included). Read-only towards the issue:
// a closed or merged item never changes the Everstack status. Any failure
// keeps the stored link; it never fails the detail.
func (g *GitHubService) DetailLinks(ctx context.Context, tenantID, fingerprint string) []GitHubLink {
	if g == nil || g.svc == nil {
		return nil
	}
	links, err := g.svc.pg.ListGitHubLinks(ctx, tenantID, fingerprint)
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("issues: GitHub links could not be read")
		return nil
	}
	if g.gh == nil || len(links) == 0 {
		return links
	}
	now := g.now()
	var stale []int
	g.mu.Lock()
	for i, l := range links {
		if l.StateReason == GitHubReasonMoved || now.Sub(l.LastSyncedAt) < githubLinkRefresh {
			continue
		}
		if at, ok := g.attempts[l.ID]; ok && now.Sub(at) < githubLinkRefresh {
			continue
		}
		g.attempts[l.ID] = now
		stale = append(stale, i)
	}
	if len(g.attempts) > 10000 {
		for id, at := range g.attempts {
			if now.Sub(at) >= githubLinkRefresh {
				delete(g.attempts, id)
			}
		}
	}
	g.mu.Unlock()
	if len(stale) == 0 {
		return links
	}
	org, err := g.org(ctx)
	if err != nil {
		return links
	}
	rctx, cancel := context.WithTimeout(ctx, githubRefreshBudget)
	defer cancel()
	var wg sync.WaitGroup
	for _, i := range stale {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if fresh := g.refreshLink(rctx, org, links[i]); fresh != nil {
				links[i] = *fresh
			}
		}(i)
	}
	wg.Wait()
	return links
}

// refreshLink re-reads one link through the installation and App that made
// it, only while that installation is still active in the same organization
// with the same App, and only when GitHub's id for the item still matches.
func (g *GitHubService) refreshLink(ctx context.Context, org string, l GitHubLink) *GitHubLink {
	inst, err := g.gh.Installation(ctx, org, l.InstallationID)
	if err != nil || inst.AppID != l.AppID {
		return nil
	}
	app, _, err := g.gh.ClientFor(ctx, org, inst)
	if err != nil {
		return nil
	}
	owner, name, err := github.SplitFullName(l.RepositoryFullName)
	if err != nil {
		return nil
	}
	it, _, state, reason, err := readItem(ctx, app, inst.InstallationID, owner, name, l.Number)
	if err != nil {
		logger.WithFields("link_id", l.ID, "error", err.Error()).Debug("issues: GitHub link refresh failed")
		return nil
	}
	if it.ID != l.IssueID {
		// Another item now answers at this repository and number (the
		// linked one was transferred or the repository replaced): mark the
		// link moved, keep its last known state, and stop re-reading it.
		moved, err := g.svc.pg.UpdateGitHubLinkState(ctx, l.TenantID, l.ID, l.Title, l.State, GitHubReasonMoved)
		if err != nil {
			return nil
		}
		return moved
	}
	fresh, err := g.svc.pg.UpdateGitHubLinkState(ctx, l.TenantID, l.ID, it.Title, state, reason)
	if err != nil {
		return nil
	}
	return fresh
}
