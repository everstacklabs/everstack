// Package issues is the ConnectRPC handler for the Issues (error-tracking)
// service. It is a thin transport layer over internal/issues: extract the
// tenant from context, delegate, and map domain types to proto.
package issues

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	issuepkg "github.com/everstacklabs/everstack/internal/issues"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	issuespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/issues/v1/issuesconnect"
	gwruntime "github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// requireTenantID enforces the tenant-from-context contract (never req.Msg).
func requireTenantID(ctx context.Context) (string, error) {
	if tid := contextkeys.GetTenantID(ctx); tid != "" {
		return tid, nil
	}
	return "", connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
}

// callerFrom resolves who is asking. The user id is the authenticated one
// (console session, Cloud user or CLI login), never a request field; a plain
// API key has none. Admin is a verified owner or admin of the workspace.
// How the caller is named comes from the server's resolver, never from the
// request.
func callerFrom(ctx context.Context) issuepkg.Caller {
	return issuepkg.Caller{
		UserID: contextkeys.GetAuthenticatedUserID(ctx),
		Admin:  contextkeys.IsVerifiedOrgAdmin(ctx),
	}
}

// collabError maps a label or comment failure to a status. Domain errors
// carry text safe to show; anything else is logged and returned as Internal
// with a generic message, so driver text never reaches the client.
func collabError(err error) error {
	switch {
	case errors.Is(err, issuepkg.ErrNoUser), errors.Is(err, issuepkg.ErrForbidden):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, issuepkg.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, issuepkg.ErrLabelLimit):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case issuepkg.IsClientError(err):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		logger.WithError(err).Error("issues: label or comment storage failed")
		return connect.NewError(connect.CodeInternal, errors.New("the change could not be saved; try again"))
	}
}

// Server implements the IssuesService gRPC server.
type Server struct {
	ctx                 context.Context
	svc                 *issuepkg.Service
	gh                  *issuepkg.GitHubService
	serviceInterceptors []connect.Interceptor
}

// WithGitHub enables the GitHub create and link RPCs. Without it they say
// GitHub is not set up.
func (s *Server) WithGitHub(gh *issuepkg.GitHubService) *Server {
	s.gh = gh
	return s
}

func CreateServer(ctx context.Context, svc *issuepkg.Service) *Server {
	return &Server{ctx: ctx, svc: svc}
}

func (s *Server) WithInterceptors(interceptors ...connect.Interceptor) *Server {
	s.serviceInterceptors = append(s.serviceInterceptors, interceptors...)
	return s
}

func (s *Server) RegisterConnectServer(opts ...connect.HandlerOption) (string, http.Handler) {
	// The service\'s own interceptors run first, then whatever the caller
	// supplied. connect accumulates interceptors across options, so this
	// preserves the previous ordering while letting the caller pass other
	// handler options through untouched.
	all := append([]connect.HandlerOption{connect.WithInterceptors(s.serviceInterceptors...)}, opts...)
	return issuesconnect.NewIssuesServiceHandler(s, all...)
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return issuespb.File_everstack_issues_v1_issues_service_proto
}

func (s *Server) AppName() string      { return issuesconnect.IssuesServiceName }
func (s *Server) MethodPrefix() string { return issuesconnect.IssuesServiceName }

// RegisterGateway mounts the IssuesService REST routes (its google.api.http
// options) on the JSON gateway mux, for API-key callers such as the SDKs.
// They forward to the Connect handler, so its tenant checks apply unchanged;
// like every REST route, a browser session is not forwarded and stays on
// Connect.
func (s *Server) RegisterGateway(ctx context.Context, mux *gwruntime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return issuespb.RegisterIssuesServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

func (s *Server) ExplainIssue(ctx context.Context, req *connect.Request[issuespb.ExplainIssueRequest]) (*connect.Response[issuespb.ExplainIssueResponse], error) {
	if _, err := requireTenantID(ctx); err != nil {
		return nil, err
	}
	for _, ts := range []*timestamppb.Timestamp{req.Msg.GetFrom(), req.Msg.GetTo()} {
		if ts != nil && ts.CheckValid() != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("from and to must be valid timestamps"))
		}
	}
	from, to, err := windowFromReq(req.Msg.GetFrom(), req.Msg.GetTo())
	if err != nil {
		return nil, err
	}
	d, err := s.svc.ExplainIssue(ctx, req.Msg.GetFingerprint(), from, to)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&issuespb.ExplainIssueResponse{Diagnosis: toProtoDiagnosis(d)}), nil
}

// ─── RPCs ────────────────────────────────────────────────────────────

func (s *Server) ListIssues(ctx context.Context, req *connect.Request[issuespb.ListIssuesRequest]) (*connect.Response[issuespb.ListIssuesResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	from, to, err := windowFromReq(req.Msg.GetFrom(), req.Msg.GetTo())
	if err != nil {
		return nil, err
	}
	cats := make([]string, 0, len(req.Msg.GetCategories()))
	for _, c := range req.Msg.GetCategories() {
		if v := categoryToString(c); v != "" {
			cats = append(cats, v)
		}
	}
	res, err := s.svc.ListIssues(ctx, tenantID, issuepkg.ListParams{
		From:         from,
		To:           to,
		StatusFilter: statusToString(req.Msg.GetStatusFilter()),
		Query:        req.Msg.GetQuery(),
		Limit:        int(req.Msg.GetLimit()),
		Offset:       int(req.Msg.GetOffset()),
		Sort:         sortToString(req.Msg.GetSort()),
		Categories:   cats,
		Providers:    nonEmpty(req.Msg.GetProviders()),
		Environments: nonEmpty(req.Msg.GetEnvironments()),
		Assignee:     strings.TrimSpace(req.Msg.GetAssignee()),
		OnlyNew:      req.Msg.GetOnlyNew(),
		OnlySpiking:  req.Msg.GetOnlySpiking(),
		SDKOnly:      req.Msg.GetSdkOnly(),
		Labels:       normalizedLabels(req.Msg.GetLabels()),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*issuespb.Issue, 0, len(res.Issues))
	for i := range res.Issues {
		out = append(out, toProtoIssue(res.Issues[i]))
	}
	return connect.NewResponse(&issuespb.ListIssuesResponse{
		Issues: out,
		Total:  int32(res.Total),
		StatusCounts: &issuespb.IssueStatusCounts{
			Unresolved: int32(res.Counts.Unresolved),
			Regressed:  int32(res.Counts.Regressed),
			Resolved:   int32(res.Counts.Resolved),
			Ignored:    int32(res.Counts.Ignored),
		},
		Truncated: res.Truncated,
		Summary: &issuespb.IssueSummary{
			New:           int32(res.Summary.New),
			Spiking:       int32(res.Summary.Spiking),
			UsersAffected: res.Summary.UsersAffected,
		},
		Environments:           res.Environments,
		Providers:              res.Providers,
		PreviousWindowComplete: res.PreviousWindowComplete,
		UsersUnavailable:       res.UsersUnavailable,
	}), nil
}

func (s *Server) GetIssue(ctx context.Context, req *connect.Request[issuespb.GetIssueRequest]) (*connect.Response[issuespb.GetIssueResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetFingerprint() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fingerprint required"))
	}
	from, to, err := windowFromReq(req.Msg.GetFrom(), req.Msg.GetTo())
	if err != nil {
		return nil, err
	}
	detail, err := s.svc.GetIssue(ctx, tenantID, callerFrom(ctx), req.Msg.GetFingerprint(), from, to, req.Msg.GetInterval())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	occ := make([]*issuespb.Occurrence, 0, len(detail.Occurrences))
	for _, o := range detail.Occurrences {
		occ = append(occ, &issuespb.Occurrence{
			TraceId:   o.TraceID,
			SpanId:    o.SpanID,
			SpanName:  o.SpanName,
			Timestamp: timestamppb.New(o.Timestamp),
			Message:   o.Message,
		})
	}
	trend := make([]*issuespb.TrendPoint, 0, len(detail.Trend))
	for _, t := range detail.Trend {
		trend = append(trend, &issuespb.TrendPoint{Timestamp: timestamppb.New(t.Timestamp), Count: t.Count})
	}

	var latest *issuespb.EventDetail
	if detail.LatestEvent != nil {
		latest = &issuespb.EventDetail{
			TraceId:    detail.LatestEvent.TraceID,
			SpanId:     detail.LatestEvent.SpanID,
			Timestamp:  timestamppb.New(detail.LatestEvent.Timestamp),
			Message:    detail.LatestEvent.Message,
			Attributes: detail.LatestEvent.Attributes,
		}
	}
	crumbs := make([]*issuespb.SpanCrumb, 0, len(detail.Breadcrumbs))
	for _, c := range detail.Breadcrumbs {
		crumbs = append(crumbs, &issuespb.SpanCrumb{
			SpanId:        c.SpanID,
			ParentSpanId:  c.ParentSpanID,
			Name:          c.Name,
			StatusCode:    c.StatusCode,
			StatusMessage: c.StatusMessage,
			Timestamp:     timestamppb.New(c.Timestamp),
			DurationMs:    c.DurationMs,
		})
	}
	tags := make([]*issuespb.TagDistribution, 0, len(detail.Tags))
	for _, d := range detail.Tags {
		vals := make([]*issuespb.TagValue, 0, len(d.Values))
		for _, v := range d.Values {
			vals = append(vals, &issuespb.TagValue{Value: v.Value, Count: v.Count})
		}
		tags = append(tags, &issuespb.TagDistribution{Key: d.Key, Total: d.Total, Values: vals})
	}
	activity := make([]*issuespb.IssueActivity, 0, len(detail.Activity))
	for _, a := range detail.Activity {
		activity = append(activity, &issuespb.IssueActivity{
			Actor:      a.Actor,
			Action:     a.Action,
			FromStatus: a.FromStatus,
			ToStatus:   a.ToStatus,
			Note:       a.Note,
			CreatedAt:  timestamppb.New(a.CreatedAt),
		})
	}

	return connect.NewResponse(&issuespb.GetIssueResponse{
		Issue:       toProtoIssue(detail.Issue),
		Occurrences: occ,
		Trend:       trend,
		LatestEvent: latest,
		Breadcrumbs: crumbs,
		Tags:        tags,
		Users:       detail.Users,
		Sessions:    detail.Sessions,
		Interval:    detail.Interval,
		Activity:    activity,

		PreviousWindowComplete: detail.PreviousWindowComplete,
		Stacktrace:             detail.Stacktrace,
		Timeline:               toProtoTimeline(detail.Timeline),
		TimelineHasMore:        detail.TimelineHasMore,
		GithubLinks:            toProtoLinks(s.gh.DetailLinks(ctx, tenantID, req.Msg.GetFingerprint())),
	}), nil
}

func (s *Server) UpdateIssueStatus(ctx context.Context, req *connect.Request[issuespb.UpdateIssueStatusRequest]) (*connect.Response[issuespb.UpdateIssueStatusResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	if req.Msg.GetFingerprint() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fingerprint required"))
	}
	// An unspecified status is an assignment-only change: the service keeps the
	// stored status (and its resolved_at), so assigning a regressed issue
	// leaves it regressed.
	status := statusToString(req.Msg.GetStatus())
	if status == issuepkg.StatusRegressed {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("status must be unresolved, resolved or ignored"))
	}
	if status == "" && req.Msg.Assignee == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("nothing to change: pass a status or an assignee"))
	}
	st := &issuepkg.IssueState{
		Fingerprint: req.Msg.GetFingerprint(),
		Status:      status,
		Signature:   req.Msg.GetSignature(),
		Title:       req.Msg.GetTitle(),
	}
	if req.Msg.Assignee != nil {
		st.Assignee = req.Msg.Assignee
	}
	if req.Msg.GetSnoozeUntil() != nil {
		t := req.Msg.GetSnoozeUntil().AsTime()
		st.SnoozeUntil = &t
	}
	// The actor is the signed-in user (console session or Cloud user), so the
	// activity log names who triaged; "system" only when there is none.
	iss, err := s.svc.UpdateStatus(ctx, tenantID, callerFrom(ctx), st)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&issuespb.UpdateIssueStatusResponse{Issue: toProtoIssue(*iss)}), nil
}

func (s *Server) AddIssueLabel(ctx context.Context, req *connect.Request[issuespb.AddIssueLabelRequest]) (*connect.Response[issuespb.AddIssueLabelResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	added, labels, err := s.svc.AddLabel(ctx, tenantID, callerFrom(ctx), req.Msg.GetFingerprint(), req.Msg.GetLabel())
	if err != nil {
		return nil, collabError(err)
	}
	return connect.NewResponse(&issuespb.AddIssueLabelResponse{Labels: labels, Added: added}), nil
}

func (s *Server) RemoveIssueLabel(ctx context.Context, req *connect.Request[issuespb.RemoveIssueLabelRequest]) (*connect.Response[issuespb.RemoveIssueLabelResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	removed, labels, err := s.svc.RemoveLabel(ctx, tenantID, callerFrom(ctx), req.Msg.GetFingerprint(), req.Msg.GetLabel())
	if err != nil {
		return nil, collabError(err)
	}
	return connect.NewResponse(&issuespb.RemoveIssueLabelResponse{Labels: labels, Removed: removed}), nil
}

func (s *Server) ListIssueLabels(ctx context.Context, _ *connect.Request[issuespb.ListIssueLabelsRequest]) (*connect.Response[issuespb.ListIssueLabelsResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	labels, err := s.svc.WorkspaceLabels(ctx, tenantID)
	if err != nil {
		return nil, collabError(err)
	}
	out := make([]*issuespb.LabelCount, 0, len(labels))
	for _, l := range labels {
		out = append(out, &issuespb.LabelCount{Label: l.Label, Count: l.Count})
	}
	return connect.NewResponse(&issuespb.ListIssueLabelsResponse{Labels: out}), nil
}

func (s *Server) AddIssueComment(ctx context.Context, req *connect.Request[issuespb.AddIssueCommentRequest]) (*connect.Response[issuespb.AddIssueCommentResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	e, err := s.svc.AddComment(ctx, tenantID, callerFrom(ctx), req.Msg.GetFingerprint(), req.Msg.GetBody())
	if err != nil {
		return nil, collabError(err)
	}
	return connect.NewResponse(&issuespb.AddIssueCommentResponse{Entry: toProtoEntry(e)}), nil
}

func (s *Server) UpdateIssueComment(ctx context.Context, req *connect.Request[issuespb.UpdateIssueCommentRequest]) (*connect.Response[issuespb.UpdateIssueCommentResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	e, err := s.svc.UpdateComment(ctx, tenantID, callerFrom(ctx), req.Msg.GetId(), req.Msg.GetBody())
	if err != nil {
		return nil, collabError(err)
	}
	return connect.NewResponse(&issuespb.UpdateIssueCommentResponse{Entry: toProtoEntry(e)}), nil
}

func (s *Server) DeleteIssueComment(ctx context.Context, req *connect.Request[issuespb.DeleteIssueCommentRequest]) (*connect.Response[issuespb.DeleteIssueCommentResponse], error) {
	tenantID, err := requireTenantID(ctx)
	if err != nil {
		return nil, err
	}
	e, err := s.svc.DeleteComment(ctx, tenantID, callerFrom(ctx), req.Msg.GetId())
	if err != nil {
		return nil, collabError(err)
	}
	return connect.NewResponse(&issuespb.DeleteIssueCommentResponse{Entry: toProtoEntry(e)}), nil
}

// ─── mapping helpers ─────────────────────────────────────────────────

// normalizedLabels lowercases and trims the label filter, dropping empties.
// An invalid value cannot match a stored label, so it is kept and matches
// nothing rather than being an error.
func normalizedLabels(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			out = append(out, v)
		}
	}
	return out
}

var timelineKinds = map[string]issuespb.TimelineKind{
	issuepkg.KindStatus:     issuespb.TimelineKind_TIMELINE_KIND_STATUS,
	issuepkg.KindAssignment: issuespb.TimelineKind_TIMELINE_KIND_ASSIGNMENT,
	issuepkg.KindLabel:      issuespb.TimelineKind_TIMELINE_KIND_LABEL,
	issuepkg.KindComment:    issuespb.TimelineKind_TIMELINE_KIND_COMMENT,
	issuepkg.KindFirstSeen:  issuespb.TimelineKind_TIMELINE_KIND_FIRST_SEEN,
	issuepkg.KindRegressed:  issuespb.TimelineKind_TIMELINE_KIND_REGRESSED,
	issuepkg.KindGitHub:     issuespb.TimelineKind_TIMELINE_KIND_GITHUB,
	issuepkg.KindAlert:      issuespb.TimelineKind_TIMELINE_KIND_ALERT,
}

func toProtoEntry(e issuepkg.TimelineEntry) *issuespb.TimelineEntry {
	return &issuespb.TimelineEntry{
		Id:            e.ID,
		Kind:          timelineKinds[e.Kind],
		ActorDisplay:  e.ActorDisplay,
		Body:          e.Body,
		FromStatus:    e.FromStatus,
		ToStatus:      e.ToStatus,
		Label:         e.Label,
		At:            timestamppb.New(e.At),
		Editable:      e.Editable,
		Deleted:       e.Deleted,
		Action:        e.Action,
		Assignee:      e.Assignee,
		CanEdit:       e.CanEdit,
		Edited:        e.Edited,
		CommentId:     e.CommentID,
		Url:           e.URL,
		AlertRuleName: e.AlertRuleName,
	}
}

func toProtoTimeline(in []issuepkg.TimelineEntry) []*issuespb.TimelineEntry {
	out := make([]*issuespb.TimelineEntry, 0, len(in))
	for _, e := range in {
		out = append(out, toProtoEntry(e))
	}
	return out
}

// windowFromReq defaults to the last 24h when the request omits a window.
// The window is half-open, [start, end). An empty or inverted window is
// rejected; a window longer than the raw span retention is shortened to it,
// since older spans no longer exist and an unbounded window would only cost.
func windowFromReq(from, to *timestamppb.Timestamp) (time.Time, time.Time, error) {
	end := time.Now().UTC()
	if to != nil {
		end = to.AsTime()
	}
	start := end.Add(-24 * time.Hour)
	if from != nil {
		start = from.AsTime()
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, connect.NewError(connect.CodeInvalidArgument, errors.New("from must be before to"))
	}
	if end.Sub(start) > issuepkg.MaxWindow {
		start = end.Add(-issuepkg.MaxWindow)
	}
	return start, end, nil
}

func toProtoIssue(i issuepkg.Issue) *issuespb.Issue {
	out := &issuespb.Issue{
		Diagnosis:      toProtoDiagnosis(i.Diagnosis),
		Fingerprint:    i.Fingerprint,
		Title:          i.Title,
		Signature:      i.Signature,
		Category:       categoryToProto(i.Category),
		Status:         statusToProto(i.Status),
		Count:          i.Count,
		Provider:       i.Provider,
		Model:          i.Model,
		SampleTraceIds: i.SampleTraceIDs,
		Assignee:       i.Assignee,
		Sparkline:      i.Spark,
		PreviousCount:  i.PreviousCount,
		IsNew:          i.IsNew,
		IsSpiking:      i.IsSpiking,
		Users:          i.Users,
		Providers:      i.Providers,
		Where:          i.Where,
		Labels:         i.Labels,
	}
	if i.GitHub != nil {
		out.Github = toProtoLink(*i.GitHub)
	}
	if !i.FirstSeen.IsZero() {
		out.FirstSeen = timestamppb.New(i.FirstSeen)
	}
	if !i.LastSeen.IsZero() {
		out.LastSeen = timestamppb.New(i.LastSeen)
	}
	if i.ResolvedAt != nil {
		out.ResolvedAt = timestamppb.New(*i.ResolvedAt)
	}
	if i.SnoozeUntil != nil {
		out.SnoozeUntil = timestamppb.New(*i.SnoozeUntil)
	}
	return out
}

func statusToProto(s string) issuespb.IssueStatus {
	switch s {
	case issuepkg.StatusUnresolved:
		return issuespb.IssueStatus_ISSUE_STATUS_UNRESOLVED
	case issuepkg.StatusResolved:
		return issuespb.IssueStatus_ISSUE_STATUS_RESOLVED
	case issuepkg.StatusIgnored:
		return issuespb.IssueStatus_ISSUE_STATUS_IGNORED
	case issuepkg.StatusRegressed:
		return issuespb.IssueStatus_ISSUE_STATUS_REGRESSED
	default:
		return issuespb.IssueStatus_ISSUE_STATUS_UNSPECIFIED
	}
}

func statusToString(s issuespb.IssueStatus) string {
	switch s {
	case issuespb.IssueStatus_ISSUE_STATUS_UNRESOLVED:
		return issuepkg.StatusUnresolved
	case issuespb.IssueStatus_ISSUE_STATUS_RESOLVED:
		return issuepkg.StatusResolved
	case issuespb.IssueStatus_ISSUE_STATUS_IGNORED:
		return issuepkg.StatusIgnored
	case issuespb.IssueStatus_ISSUE_STATUS_REGRESSED:
		return issuepkg.StatusRegressed
	default:
		return ""
	}
}

// sortToString maps the list sort; unspecified keeps the events order the
// CLI relies on.
func sortToString(s issuespb.IssueSort) string {
	switch s {
	case issuespb.IssueSort_ISSUE_SORT_USERS:
		return issuepkg.SortUsers
	case issuespb.IssueSort_ISSUE_SORT_NEWEST:
		return issuepkg.SortNewest
	case issuespb.IssueSort_ISSUE_SORT_RECENT:
		return issuepkg.SortRecent
	default:
		return issuepkg.SortEvents
	}
}

func nonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// categoryToString is the inverse of categoryToProto; unspecified maps to "".
func categoryToString(c issuespb.IssueCategory) string {
	for _, name := range []string{"rate_limit", "context_length", "provider_5xx", "guardrail_block", "tool_error", "timeout", "auth", "parse_error", "other"} {
		if categoryToProto(name) == c {
			return name
		}
	}
	return ""
}

func categoryToProto(c string) issuespb.IssueCategory {
	switch c {
	case "rate_limit":
		return issuespb.IssueCategory_ISSUE_CATEGORY_RATE_LIMIT
	case "context_length":
		return issuespb.IssueCategory_ISSUE_CATEGORY_CONTEXT_LENGTH
	case "provider_5xx":
		return issuespb.IssueCategory_ISSUE_CATEGORY_PROVIDER_5XX
	case "guardrail_block":
		return issuespb.IssueCategory_ISSUE_CATEGORY_GUARDRAIL_BLOCK
	case "tool_error":
		return issuespb.IssueCategory_ISSUE_CATEGORY_TOOL_ERROR
	case "timeout":
		return issuespb.IssueCategory_ISSUE_CATEGORY_TIMEOUT
	case "auth":
		return issuespb.IssueCategory_ISSUE_CATEGORY_AUTH
	case "parse_error":
		return issuespb.IssueCategory_ISSUE_CATEGORY_PARSE_ERROR
	case "other":
		return issuespb.IssueCategory_ISSUE_CATEGORY_OTHER
	default:
		return issuespb.IssueCategory_ISSUE_CATEGORY_UNSPECIFIED
	}
}

func toProtoDiagnosis(d *issuepkg.Diagnosis) *issuespb.Diagnosis {
	if d == nil {
		return nil
	}
	out := &issuespb.Diagnosis{Rule: d.Rule, Source: issuespb.DiagnosisSource_DIAGNOSIS_SOURCE_RULE,
		Headline: d.Headline, WhatHappened: d.WhatHappened, LikelyCause: d.LikelyCause, CauseNote: d.CauseNote, Fix: d.Fix, Model: d.Model}
	if d.Source == "AI" {
		out.Source = issuespb.DiagnosisSource_DIAGNOSIS_SOURCE_AI
	}
	for _, a := range d.Actions {
		out.Actions = append(out.Actions, &issuespb.DiagnosisAction{Kind: a.Kind, Label: a.Label, Params: a.Params})
	}
	return out
}
