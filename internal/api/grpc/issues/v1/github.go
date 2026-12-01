package issues

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/github"
	issuepkg "github.com/everstacklabs/everstack/internal/issues"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	issuespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var (
	errGitHubRole   = errors.New("creating and linking GitHub issues needs a workspace owner, admin or member; viewers can only read them")
	errGitHubPerson = errors.New("creating and linking GitHub issues needs a signed-in person; API keys cannot")
)

// githubWriteAllowed is the rule for GitHub writes (create, link, unlink):
// a signed-in person (console session or CLI login) whose role is above
// viewer. A plain API key has no user and is refused; so is a key that
// carries its creator's user id, since a key has no role. As for the
// gateway's other role-gated writes, a person whose role is not recorded is
// let through on a self-hosted gateway (older single-operator installs) and
// refused on a managed one.
func githubWriteAllowed(ctx context.Context) error {
	if contextkeys.GetAuthenticatedUserID(ctx) == "" {
		return connect.NewError(connect.CodePermissionDenied, issuepkg.ErrNoUser)
	}
	if !contextkeys.IsDashboardUser(ctx) {
		return connect.NewError(connect.CodePermissionDenied, errGitHubPerson)
	}
	switch strings.TrimSpace(contextkeys.GetUserRole(ctx)) {
	case "owner", "admin", "member":
		return nil
	case "":
		if !enterprise.ManagedGateway() {
			return nil
		}
	}
	return connect.NewError(connect.CodePermissionDenied, errGitHubRole)
}

// githubError maps a GitHub create or link failure to a status. GitHub
// errors and validation errors carry text safe to show; anything else is
// logged and returned as Internal with a generic message.
func githubError(err error) error {
	var ge *issuepkg.GitHubError
	if errors.As(err, &ge) {
		code := connect.CodeInternal
		switch ge.Kind {
		case issuepkg.GitHubErrInvalid:
			code = connect.CodeInvalidArgument
		case issuepkg.GitHubErrNotFound:
			code = connect.CodeNotFound
		case issuepkg.GitHubErrPermissionDenied:
			code = connect.CodePermissionDenied
		case issuepkg.GitHubErrFailedPrecondition:
			code = connect.CodeFailedPrecondition
		case issuepkg.GitHubErrUnavailable:
			code = connect.CodeUnavailable
		}
		return connect.NewError(code, errors.New(ge.Msg))
	}
	if errors.Is(err, issuepkg.ErrNoUser) {
		return connect.NewError(connect.CodePermissionDenied, err)
	}
	if issuepkg.IsClientError(err) {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	logger.WithError(err).Error("issues: GitHub request failed")
	return connect.NewError(connect.CodeInternal, errors.New("the GitHub request could not be completed; try again"))
}

var accessStates = map[github.IssueAccessState]issuespb.GitHubIssueAccess{
	github.AccessReady:                   issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_READY,
	github.AccessAppLacksPermission:      issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_APP_LACKS_PERMISSION,
	github.AccessInstallationNotApproved: issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_INSTALLATION_NOT_APPROVED,
	github.AccessUnavailable:             issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_UNAVAILABLE,
}

func (s *Server) GetGitHubIssueAccess(ctx context.Context, req *connect.Request[issuespb.GetGitHubIssueAccessRequest]) (*connect.Response[issuespb.GetGitHubIssueAccessResponse], error) {
	if _, err := requireTenantID(ctx); err != nil {
		return nil, err
	}
	canWrite := githubWriteAllowed(ctx) == nil
	// Only someone who can act on the answer may force GitHub to be asked
	// again; everyone else reads the cached one.
	res, err := s.gh.Access(ctx, req.Msg.GetRefresh() && canWrite)
	if err != nil {
		return nil, githubError(err)
	}
	out := &issuespb.GetGitHubIssueAccessResponse{
		Access:               issuespb.GitHubIssueAccess_GITHUB_ISSUE_ACCESS_NOT_INSTALLED,
		CanWrite:             canWrite,
		ConsoleLinkAvailable: s.gh.ConsoleLinkAvailable(),
	}
	if !res.NotInstalled {
		out.Access = accessStates[res.Overall]
	}
	for _, a := range res.Installations {
		out.Installations = append(out.Installations, &issuespb.GitHubIssueInstallation{
			InstallationId:      a.Installation.InstallationID,
			AccountLogin:        a.Installation.AccountLogin,
			AccountType:         a.Installation.AccountType,
			Access:              accessStates[a.State],
			AppHasPermission:    a.AppHasPermission,
			InstallationGranted: a.InstallationGranted,
			FixUrl:              a.FixURL,
			Message:             a.Message,
			SharedApp:           a.SharedApp,
		})
	}
	return connect.NewResponse(out), nil
}

func (s *Server) ListGitHubIssueRepositories(ctx context.Context, req *connect.Request[issuespb.ListGitHubIssueRepositoriesRequest]) (*connect.Response[issuespb.ListGitHubIssueRepositoriesResponse], error) {
	if _, err := requireTenantID(ctx); err != nil {
		return nil, err
	}
	// The picker is for creating issues: only callers who may create one
	// list the installation's repositories.
	if err := githubWriteAllowed(ctx); err != nil {
		return nil, err
	}
	repos, truncated, err := s.gh.Repositories(ctx, req.Msg.GetInstallationId())
	if err != nil {
		return nil, githubError(err)
	}
	out := make([]*issuespb.GitHubIssueRepository, 0, len(repos))
	for _, r := range repos {
		out = append(out, &issuespb.GitHubIssueRepository{Id: r.ID, FullName: r.FullName, Private: r.Private})
	}
	return connect.NewResponse(&issuespb.ListGitHubIssueRepositoriesResponse{Repositories: out, Truncated: truncated}), nil
}

func (s *Server) PreviewGitHubIssue(ctx context.Context, req *connect.Request[issuespb.PreviewGitHubIssueRequest]) (*connect.Response[issuespb.PreviewGitHubIssueResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if s.gh == nil {
		return nil, githubError(&issuepkg.GitHubError{Kind: issuepkg.GitHubErrFailedPrecondition, Msg: "GitHub is not set up on this gateway"})
	}
	title, body, err := s.gh.Preview(ctx, tenantID, req.Msg.GetFingerprint())
	if err != nil {
		return nil, githubError(err)
	}
	return connect.NewResponse(&issuespb.PreviewGitHubIssueResponse{
		Title: title, Body: body, ConsoleLinkAvailable: s.gh.ConsoleLinkAvailable(),
	}), nil
}

func (s *Server) CreateGitHubIssue(ctx context.Context, req *connect.Request[issuespb.CreateGitHubIssueRequest]) (*connect.Response[issuespb.CreateGitHubIssueResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := githubWriteAllowed(ctx); err != nil {
		return nil, err
	}
	link, err := s.gh.Create(ctx, tenantID, callerFrom(ctx), issuepkg.CreateParams{
		Fingerprint:    req.Msg.GetFingerprint(),
		InstallationID: req.Msg.GetInstallationId(),
		Repository:     req.Msg.GetRepository(),
		Title:          req.Msg.GetTitle(),
		Body:           req.Msg.GetBody(),
		ConfirmPublic:  req.Msg.GetConfirmPublic(),
	})
	if err != nil {
		return nil, githubError(err)
	}
	return connect.NewResponse(&issuespb.CreateGitHubIssueResponse{Link: toProtoLink(*link)}), nil
}

func (s *Server) LinkGitHubIssue(ctx context.Context, req *connect.Request[issuespb.LinkGitHubIssueRequest]) (*connect.Response[issuespb.LinkGitHubIssueResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := githubWriteAllowed(ctx); err != nil {
		return nil, err
	}
	link, already, err := s.gh.Link(ctx, tenantID, callerFrom(ctx), req.Msg.GetFingerprint(), req.Msg.GetUrl())
	if err != nil {
		return nil, githubError(err)
	}
	return connect.NewResponse(&issuespb.LinkGitHubIssueResponse{Link: toProtoLink(*link), AlreadyLinked: already}), nil
}

func (s *Server) UnlinkGitHubIssue(ctx context.Context, req *connect.Request[issuespb.UnlinkGitHubIssueRequest]) (*connect.Response[issuespb.UnlinkGitHubIssueResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if err := githubWriteAllowed(ctx); err != nil {
		return nil, err
	}
	if err := s.gh.Unlink(ctx, tenantID, callerFrom(ctx), req.Msg.GetId()); err != nil {
		return nil, githubError(err)
	}
	return connect.NewResponse(&issuespb.UnlinkGitHubIssueResponse{}), nil
}

var linkKinds = map[string]issuespb.GitHubLinkKind{
	issuepkg.GitHubKindIssue:       issuespb.GitHubLinkKind_GITHUB_LINK_KIND_ISSUE,
	issuepkg.GitHubKindPullRequest: issuespb.GitHubLinkKind_GITHUB_LINK_KIND_PULL_REQUEST,
}

var linkStates = map[string]issuespb.GitHubLinkState{
	issuepkg.GitHubStateOpen:   issuespb.GitHubLinkState_GITHUB_LINK_STATE_OPEN,
	issuepkg.GitHubStateClosed: issuespb.GitHubLinkState_GITHUB_LINK_STATE_CLOSED,
	issuepkg.GitHubStateMerged: issuespb.GitHubLinkState_GITHUB_LINK_STATE_MERGED,
}

func toProtoLink(l issuepkg.GitHubLink) *issuespb.GitHubLink {
	return &issuespb.GitHubLink{
		Id:           l.ID,
		Url:          l.URL,
		Repository:   l.RepositoryFullName,
		Number:       int32(l.Number),
		Kind:         linkKinds[l.Kind],
		Title:        l.Title,
		State:        linkStates[l.State],
		StateReason:  l.StateReason,
		UpdatedAt:    timestamppb.New(l.UpdatedAt),
		LastSyncedAt: timestamppb.New(l.LastSyncedAt),
	}
}

func toProtoLinks(in []issuepkg.GitHubLink) []*issuespb.GitHubLink {
	out := make([]*issuespb.GitHubLink, 0, len(in))
	for _, l := range in {
		out = append(out, toProtoLink(l))
	}
	return out
}
