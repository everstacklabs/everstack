package v1

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/everstacklabs/everstack/internal/hosting/scopes"
	"github.com/everstacklabs/everstack/internal/hosting/usage"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/sandbox/loghistory"
	"github.com/gorilla/mux"
)

// Scoped reads (plan Phase 2). Every route is POST with a JSON body that
// names the scope by slugs or ids; the server resolves it within the
// verified tenant. A foreign, missing, deleted or unreadable scope, and a
// caller who may not read scopes at all, get the one 404 of the resolve
// route. Routes that return machine output or machine metrics refuse under
// zero retention first (403), then re-check the session and membership.
const (
	scopeLogsListPath      = "/v1/hosting/scopes/logs/list"
	scopeLogsCountPath     = "/v1/hosting/scopes/logs/count"
	scopeLogsStreamPath    = "/v1/hosting/scopes/logs/stream"
	scopeInstanceListPath  = "/v1/hosting/scopes/instance-logs/list"
	scopeInstanceCountPath = "/v1/hosting/scopes/instance-logs/count"
	scopeActivityPath      = "/v1/hosting/scopes/activity/list"
	scopeMetricsPath       = "/v1/hosting/scopes/metrics/series"
	scopeUsagePath         = "/v1/hosting/scopes/usage/list"

	maxScopeRequestBytes = 4096
	scopeReadTimeout     = 10 * time.Second
	scopeDefaultWindow   = 24 * time.Hour
	// A count above this says "about".
	scopeExactCount = 10000
)

func registerHostingScopeReads(t *HostingRoutes) {
	add := t.group(HostingRoute{Owner: "scopes", Instances: "scopes", Auth: AuthTenantVerified, Handle: (*Server).HandleHostingScopeReads})
	// Machine output: observability.read on the route; the handler adds the
	// per-kind read (sandboxes.read for every machine kind) through the
	// resolver, and instance Logs checks sandboxes.read itself (plan 5.5).
	add(http.MethodPost, scopeLogsListPath, "observability.read")
	add(http.MethodPost, scopeLogsCountPath, "observability.read")
	add(http.MethodPost, scopeLogsStreamPath, "observability.read")
	add(http.MethodPost, scopeInstanceListPath, "observability.read")
	add(http.MethodPost, scopeInstanceCountPath, "observability.read")
	add(http.MethodPost, scopeActivityPath, "sandboxes.read")
	add(http.MethodPost, scopeMetricsPath, "sandboxes.read")
	add(http.MethodPost, scopeUsagePath, "sandboxes.read")
}

var (
	errScopeChanged   = errors.New("scope changed")
	scopeTimestamp    = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|\+00:00)$`)
	scopeMonthPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}$`)
)

// scopeReadRequest is the whole body. Unknown fields are refused.
type scopeReadRequest struct {
	Project    string `json:"project"`
	Env        string `json:"env"`
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	From       string `json:"from"`
	To         string `json:"to"`
	Before     string `json:"before"`
	Resume     string `json:"resume"`
	Search     string `json:"search"`
	ErrorsOnly bool   `json:"errors_only"`
	Month      string `json:"month"`
	Range      string `json:"range"`

	from, to time.Time
}

func (q scopeReadRequest) ref() scopes.ScopeRef {
	return scopes.ScopeRef{Project: q.Project, Environment: q.Env, Kind: q.Kind, ID: q.ID}
}

func decodeScopeRequest(r *http.Request, template string) (scopeReadRequest, error) {
	var q scopeReadRequest
	invalid := projects.ErrInvalid
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || len(r.Header.Values("Content-Type")) != 1 ||
		len(r.Header.Values("Content-Encoding")) != 0 || r.Body == nil || r.ContentLength > maxScopeRequestBytes ||
		r.URL.RawQuery != "" || r.URL.ForceQuery || len(r.URL.Path) > 2048 {
		return q, invalid
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxScopeRequestBytes+1))
	if err != nil || len(body) > maxScopeRequestBytes {
		return q, invalid
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&q); err != nil {
		return q, invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return q, invalid
	}
	for _, v := range []string{q.Project, q.Env, q.Kind, q.ID} {
		if v != "" && !validScopeValue(v) {
			return q, invalid
		}
	}
	if len(q.Before) > 512 || len(q.Resume) > 512 || len(q.Search) > loghistory.ScopeSearchBytes ||
		strings.IndexFunc(q.Search, func(r rune) bool { return r == 0 }) >= 0 {
		return q, invalid
	}
	parse := func(text string, t *time.Time) bool {
		if text == "" {
			return true
		}
		if !scopeTimestamp.MatchString(text) {
			return false
		}
		parsed, err := time.Parse(time.RFC3339Nano, text)
		*t = parsed.UTC()
		return err == nil && t.Year() >= 1970 && t.Year() <= 2261
	}
	if !parse(q.From, &q.from) || !parse(q.To, &q.to) || !q.to.IsZero() && q.to.Before(q.from) {
		return q, invalid
	}
	instance := template == scopeInstanceListPath || template == scopeInstanceCountPath
	logs := template == scopeLogsListPath || template == scopeLogsCountPath || template == scopeLogsStreamPath || instance
	switch {
	case instance && (q.Project != "" || q.Env != "" || q.Kind != "" || q.ID != ""):
		return q, invalid
	case !instance && q.Project == "":
		return q, invalid
	case !logs && (q.Search != "" || q.ErrorsOnly || q.From != "" || q.To != "" || q.Resume != ""):
		return q, invalid
	case template != scopeLogsListPath && template != scopeInstanceListPath && template != scopeActivityPath && q.Before != "":
		return q, invalid
	case template != scopeLogsStreamPath && q.Resume != "":
		return q, invalid
	case template == scopeLogsStreamPath && q.To != "":
		return q, invalid
	case template != scopeUsagePath && q.Month != "", q.Month != "" && !scopeMonthPattern.MatchString(q.Month):
		return q, invalid
	case template != scopeMetricsPath && q.Range != "", q.Range != "" && q.Range != "24h" && q.Range != "7d":
		return q, invalid
	}
	return q, nil
}

// HandleHostingScopeReads serves every scoped read route.
func (s *Server) HandleHostingScopeReads(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	tenant, ok := s.requireVerifiedTenantHTTP(w, r)
	if !ok {
		return
	}
	route := mux.CurrentRoute(r)
	svc := s.hostingScopesFor(tenant)
	if route == nil || svc == nil || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	template, err := route.GetPathTemplate()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	// The branch's log routes read the hop from the header as well as the
	// context. An agent never reads a scope: it gets the scope 404.
	if contextkeys.AgentHop(contextkeys.ReadAgentHop(ctx, r.Header)) != 0 || !hostingScopeReader(ctx, tenant) {
		writeScopeError(w, scopes.ErrNotFound)
		return
	}
	if code, msg := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{RequireJSON: true}); code != 0 {
		writeJSONError(w, code, msg)
		return
	}
	req, err := decodeScopeRequest(r, template)
	if err != nil {
		writeScopeError(w, err)
		return
	}
	switch template {
	case scopeLogsStreamPath:
		s.serveScopeStream(w, r, tenant, svc, req)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, scopeReadTimeout)
	defer cancel()
	var out any
	switch template {
	case scopeLogsListPath, scopeInstanceListPath:
		out, err = s.scopeLogsList(ctx, r, tenant, svc, req, template == scopeInstanceListPath)
	case scopeLogsCountPath:
		out, err = s.scopeLogsCount(ctx, r, tenant, svc, req)
	case scopeInstanceCountPath:
		out, err = s.scopeInstanceCount(ctx, tenant, svc, req)
	case scopeActivityPath:
		out, err = s.scopeActivity(ctx, r, tenant, svc, req)
	case scopeMetricsPath:
		out, err = s.scopeMetrics(ctx, r, tenant, svc, req)
	case scopeUsagePath:
		out, err = s.scopeUsage(ctx, r, tenant, svc, req)
	default:
		http.NotFound(w, r)
		return
	}
	if err == nil && ctx.Err() != nil {
		err = errScopeUnavailable
	}
	if err != nil {
		writeScopeError(w, err)
		return
	}
	writeHostingJSON(w, out)
}

func writeScopeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, scopes.ErrNotFound), errors.Is(err, projects.ErrNotFound), errors.Is(err, projects.ErrForbidden):
		writeJSONError(w, http.StatusNotFound, scopes.ErrNotFound.Error())
	case errors.Is(err, errScopeRetention):
		writeJSONError(w, http.StatusForbidden, retention.ErrContentPersistence.Error())
	case errors.Is(err, projects.ErrInvalid), errors.Is(err, loghistory.ErrBadCursor):
		writeJSONError(w, http.StatusBadRequest, projects.ErrInvalid.Error())
	case errors.Is(err, errScopeChanged):
		writeHostingError(w, &projects.Conflict{Code: "scope_changed", Message: "The scope changed."})
	case errors.Is(err, scopes.ErrTooLarge), loghistory.IsRangeTooLarge(err):
		writeJSONError(w, http.StatusUnprocessableEntity, "History range too large.")
	case errors.Is(err, errLogBusy):
		writeScopeBusy(w, "2", "history_busy", "History busy.")
	case errors.Is(err, errScopeStreams):
		writeScopeBusy(w, "15", "too_many_streams", scopeStreamsMessage)
	default:
		writeJSONError(w, http.StatusServiceUnavailable, "hosting unavailable")
	}
}

// writeScopeBusy refuses with 429 and says by code which of the two limits
// it was: a reader slot comes back by itself, a stream slot only when
// another stream closes. A client tells them apart by the code, never by
// the message.
func writeScopeBusy(w http.ResponseWriter, retryAfter, code, message string) {
	w.Header().Set("Retry-After", retryAfter)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "error": message})
}

var errLogBusy = errors.New("history busy")

// scopeLogs is the machine-output reader and the plan retention in days.
func (s *Server) scopeLogs(ctx context.Context, tenant string) (loghistory.ScopeReader, int, error) {
	h := s.sandboxLogHistory
	if h == nil || h.reader == nil || h.retention == nil {
		return nil, 0, errScopeUnavailable
	}
	reader, ok := h.reader.(loghistory.ScopeReader)
	if !ok {
		return nil, 0, errScopeUnavailable
	}
	days, known := h.retention(ctx, tenant)
	if !known || days <= 0 {
		return nil, 0, errScopeUnavailable
	}
	return reader, days, nil
}

// scopeLogWindow is page one's window: the request's, ending no later than
// anchor, starting no earlier than the retention floor at now.
func scopeLogWindow(req scopeReadRequest, anchor, now time.Time, days int) (time.Time, time.Time) {
	to := req.to
	if to.IsZero() || to.After(anchor) {
		to = anchor
	}
	from := req.from
	if from.IsZero() {
		from = to.Add(-scopeDefaultWindow)
	}
	if floor := scopeRetentionFloor(now, days); from.Before(floor) {
		from = floor
	}
	if from.After(to) {
		from = to
	}
	return from, to
}

// scopeRetentionFloor is the oldest line any log read returns: now minus
// the caller's retention, decided per request and never taken from a token
// (security review L1).
func scopeRetentionFloor(now time.Time, days int) time.Time {
	return now.AddDate(0, 0, -days)
}

// scopeLogVisible builds one log read's view: the caller, the resolved
// scope and the windows it may read. instance reads the instance Logs set,
// bounded by limit query windows.
//
// It carries three fences, each bound to the membership and retention:
//   - fence, the bounded view (members with their clipped windows, the
//     private right, hidden machines), for history pages and counts;
//   - members, the member set without timestamps, for a stream;
//   - access, the caller alone (membership, private right, retention), for
//     a stream's end reason and for resume tokens.
type scopeLogVisible struct {
	resolved scopes.Resolved
	visible  scopes.Visible
	fence    [32]byte
	members  [32]byte
	access   [32]byte
	view     scopeView
}

func (s *Server) scopeLogVisible(ctx context.Context, r *http.Request, tenant string, svc *scopes.Service,
	req scopeReadRequest, from, to time.Time, instance bool, limit, days int) (scopeLogVisible, error) {
	var out scopeLogVisible
	view, err := s.machineScopeView(ctx, tenant, "observability.read", "sandboxes.read")
	if err != nil {
		return out, err
	}
	out.view = view
	// A zero to follows now: open members end at the database's now, and
	// the hidden-machine check looks a little past it.
	hiddenTo := to
	if hiddenTo.IsZero() {
		hiddenTo = time.Now().UTC().Add(time.Minute)
	}
	if instance {
		out.resolved.Scope = scopes.Echo{Level: "instance"}
		out.visible, err = svc.InstanceVisible(view.ctx, tenant, from, hiddenTo, view.private, limit)
	} else {
		out.resolved, err = svc.Resolve(s.scopeBucketCell(view.ctx, r, tenant), tenant, req.ref(), scopes.Window{From: from, To: to})
		if err == nil {
			out.visible, err = svc.Windows(view.ctx, tenant, out.resolved.Members, from, hiddenTo, view.private, nil)
		}
	}
	if err != nil {
		return out, err
	}
	out.visible.About = out.visible.About || out.resolved.Truncated
	out.fence = withMembership(out.visible.Fence, view.member, days)
	out.members = withMembership(out.visible.Members, view.member, days)
	out.access = scopeAccessFence(view, days)
	return out, nil
}

func scopeAccessFence(view scopeView, days int) [32]byte {
	data, _ := json.Marshal([]any{view.member, view.private, days})
	return sha256.Sum256(data)
}

// logWindows are the windows ClickHouse reads: one per machine stretch,
// whatever members it came from.
func logWindows(v scopes.Visible) []loghistory.ScopeWindow {
	ws := scopes.QueryWindows(v.Windows)
	out := make([]loghistory.ScopeWindow, 0, len(ws))
	for _, w := range ws {
		out = append(out, loghistory.ScopeWindow{SandboxID: w.SandboxID, Tenants: w.Tenants, From: w.From, To: w.To, Levels: w.Levels})
	}
	return out
}

// scopeRead holds a history slot for exactly one ClickHouse read.
func (s *Server) scopeRead(ctx context.Context, tenant string, read func(context.Context) error) error {
	h := s.sandboxLogHistory
	if !h.acquire(ctx, tenant) {
		return errLogBusy
	}
	defer h.release(tenant)
	err := read(ctx)
	if loghistory.IsRangeTooLarge(err) {
		return scopes.ErrTooLarge
	}
	if err != nil {
		code := loghistory.ClickHouseErrorCode(err)
		slog.Warn("hosting scopes: log read failed", "clickhouse_code", code)
		return errScopeUnavailable
	}
	return nil
}

// scopeLine is a line with the member it was read for.
type scopeLine struct {
	loghistory.ScopeLine
	Kind       string `json:"kind,omitempty"`
	ResourceID string `json:"resource_id,omitempty"`
}

func attributeScopeLines(rows []loghistory.ScopeLine, v scopes.Visible) []scopeLine {
	out := make([]scopeLine, 0, len(rows))
	for _, l := range rows {
		line := scopeLine{ScopeLine: l}
		for _, w := range v.Windows {
			if w.SandboxID == l.SandboxID && !l.TS.Before(w.From) && !l.TS.After(w.To) && w.Kind != "" {
				line.Kind, line.ResourceID = w.Kind, w.ResourceID
				break
			}
		}
		out = append(out, line)
	}
	return out
}

// scopeToken is a keyset position signed (HMAC, with the gateway's scope
// token key) together with the verified tenant, the view's fence, the filter
// and the route. It is
// never a grant: the view is rebuilt on every request, and the retention
// floor is decided per request, never taken from a token. From is page
// one's view start, so every page of one listing sees the same members.
type scopeToken struct {
	Anchor int64  `json:"a"`
	At     int64  `json:"t"`
	From   int64  `json:"f,omitempty"`
	M      string `json:"m,omitempty"`
	B      string `json:"b,omitempty"`
	S      uint32 `json:"s,omitempty"`
	Digest string `json:"d"`
}

func scopeTokenParts(tenant string, fence [32]byte, req scopeReadRequest, kind string, t scopeToken) []any {
	t.Digest = ""
	return []any{"everstack/hosting-scope-token/v1", tenant, fence, req.ref(), req.From, req.To, req.Search, req.ErrorsOnly, kind, t}
}

func encodeScopeToken(st *scopeReadState, tenant string, fence [32]byte, req scopeReadRequest, kind string, t scopeToken) string {
	t.Digest = st.sign(scopeTokenParts(tenant, fence, req, kind, t)...)
	raw, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeScopeToken(token string) (scopeToken, error) {
	var t scopeToken
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || json.Unmarshal(raw, &t) != nil || t.Anchor <= 0 || t.At <= 0 || t.At > t.Anchor || t.Digest == "" ||
		t.From < 0 || t.From > t.Anchor {
		return t, projects.ErrInvalid
	}
	return t, nil
}

func (t scopeToken) valid(st *scopeReadState, tenant string, fence [32]byte, req scopeReadRequest, kind string) bool {
	return st.verify(t.Digest, scopeTokenParts(tenant, fence, req, kind, t)...)
}

type scopeLogsPage struct {
	Scope         scopes.Echo `json:"scope"`
	Rows          []scopeLine `json:"rows"`
	Before        string      `json:"before,omitempty"`
	Resume        string      `json:"resume,omitempty"`
	RetentionDays int         `json:"retention_days"`
	About         bool        `json:"about"`
}

func (s *Server) scopeLogsList(ctx context.Context, r *http.Request, tenant string, svc *scopes.Service, req scopeReadRequest, instance bool) (any, error) {
	if scopeRetentionRefused(ctx, tenant) {
		return nil, errScopeRetention
	}
	reader, days, err := s.scopeLogs(ctx, tenant)
	if err != nil {
		return nil, err
	}
	st := s.scopeState()
	now := time.Now().UTC()
	anchor := now
	var before *scopeToken
	if req.Before != "" {
		t, err := decodeScopeToken(req.Before)
		if err != nil || t.M == "" || t.B == "" || t.From <= 0 {
			return nil, projects.ErrInvalid
		}
		anchor, before = time.Unix(0, t.Anchor).UTC(), &t
		if anchor.After(now) {
			return nil, projects.ErrInvalid
		}
	}
	from, to := scopeLogWindow(req, anchor, now, days)
	if before != nil {
		// Page one's view start (signed), so this page decides the same
		// members over the same window. What is read is floored below.
		from = time.Unix(0, before.From).UTC()
	}
	v, err := s.scopeLogVisible(ctx, r, tenant, svc, req, from, to, instance, scopes.MaxWindows, days)
	if err != nil {
		return nil, err
	}
	// Nothing older than now minus the caller's retention is read, whatever
	// the token says.
	readFrom := from
	if floor := scopeRetentionFloor(now, days); readFrom.Before(floor) {
		readFrom = floor
	}
	q := loghistory.ScopeQuery{Windows: logWindows(v.visible), From: readFrom, To: to, Search: req.Search, ErrorsOnly: req.ErrorsOnly}
	empty := readFrom.After(to)
	if before != nil {
		if !before.valid(st, tenant, v.fence, req, "before") {
			return nil, errScopeChanged
		}
		at := time.Unix(0, before.At).UTC()
		if at.Before(from) || at.After(to) {
			return nil, projects.ErrInvalid
		}
		empty = empty || at.Before(readFrom)
		q.Cursor = &loghistory.ScopeCursor{TS: at, SandboxID: before.M, BlockID: before.B, Seq: before.S}
	}
	var page loghistory.ScopePage
	if !empty {
		if err := s.scopeRead(ctx, tenant, func(ctx context.Context) error {
			var err error
			page, err = reader.QueryScope(ctx, q)
			return err
		}); err != nil {
			return nil, err
		}
	}
	// Re-decide the view after the read; a changed fence discards the page.
	again, err := s.scopeLogVisible(ctx, r, tenant, svc, req, from, to, instance, scopes.MaxWindows, days)
	if err != nil {
		return nil, err
	}
	if again.fence != v.fence {
		return nil, errScopeChanged
	}
	out := scopeLogsPage{Scope: v.resolved.Scope, Rows: attributeScopeLines(page.Rows, v.visible), RetentionDays: days, About: v.visible.About}
	if page.More && len(page.Rows) > 0 {
		last := page.Rows[len(page.Rows)-1]
		out.Before = encodeScopeToken(st, tenant, v.fence, req, "before", scopeToken{Anchor: anchor.UnixNano(), At: last.TS.UnixNano(),
			From: from.UnixNano(), M: last.SandboxID, B: last.BlockID, S: last.Seq})
	}
	// Only page one of the default window ends where a stream starts, so
	// only it carries a resume token. It is bound to the caller, not to the
	// members: the stream decides its own members.
	if !instance && req.From == "" && req.To == "" && req.Before == "" {
		out.Resume = encodeScopeToken(st, tenant, v.access, scopeStreamRequest(req), "resume", scopeToken{Anchor: anchor.UnixNano(), At: anchor.UnixNano()})
	}
	return out, nil
}

// scopeStreamRequest is the part of a request a stream token is bound to.
func scopeStreamRequest(req scopeReadRequest) scopeReadRequest {
	return scopeReadRequest{Project: req.Project, Env: req.Env, Kind: req.Kind, ID: req.ID, Search: req.Search, ErrorsOnly: req.ErrorsOnly}
}

// scopeCount is one level of a count trail. A nil total was dropped.
type scopeCount struct {
	Level string  `json:"level"`
	Count *uint64 `json:"count"`
	About bool    `json:"about"`
}

type scopeCounts struct {
	Scope  scopes.Echo  `json:"scope"`
	Counts []scopeCount `json:"counts"`
}

// scopeCountWindows bounds one count trail's query windows, and
// scopeCountNarrowWindows its narrow half. The instance half gets what is
// left; past that its count is null and the narrow levels still count.
var (
	scopeCountWindows       = scopes.MaxCountWindows
	scopeCountNarrowWindows = scopes.MaxCountWindows / 2
)

// scopeTrail is one decision of a count trail's view.
type scopeTrail struct {
	scope      scopes.Resolved
	narrow     scopes.Visible
	inst       scopes.Visible
	instTooBig bool
	fence, key [32]byte
}

// scopeLogsCount counts the trail of a narrow scope (resource, environment,
// project) and the caller's instance total in one ClickHouse read over the
// union of the same visible windows (plan 5.5). The trail is resolved once
// at project level and members are tagged by level, so the resource level
// counts exactly the windows its own list reads. A trail is cached for a
// minute per caller view (scopeCountCache); the view is decided before the
// lookup.
func (s *Server) scopeLogsCount(ctx context.Context, r *http.Request, tenant string, svc *scopes.Service, req scopeReadRequest) (any, error) {
	if scopeRetentionRefused(ctx, tenant) {
		return nil, errScopeRetention
	}
	reader, days, err := s.scopeLogs(ctx, tenant)
	if err != nil {
		return nil, err
	}
	st := s.scopeState()
	now := time.Now().UTC()
	from, to := scopeLogWindow(req, now, now, days)
	build := func() (scopeTrail, error) {
		var tr scopeTrail
		view, err := s.machineScopeView(ctx, tenant, "observability.read", "sandboxes.read")
		if err != nil {
			return tr, err
		}
		cellCtx := s.scopeBucketCell(view.ctx, r, tenant)
		if tr.scope, err = svc.Resolve(cellCtx, tenant, req.ref(), scopes.Window{From: from, To: to}); err != nil {
			return tr, err
		}
		scope := tr.scope
		trail, err := svc.Resolve(cellCtx, tenant, scopes.ScopeRef{Project: scope.Project.ID}, scopes.Window{From: from, To: to})
		if err != nil {
			return tr, err
		}
		tr.narrow, err = svc.WindowsUpTo(view.ctx, tenant, trail.Members, from, to, view.private, func(m scopes.Member) uint8 {
			lv := scopes.LevelProject
			if scope.Environment != nil && m.Environment == scope.Environment.ID {
				lv |= scopes.LevelEnvironment
				if scope.Resource != nil && m.Kind == scope.Resource.Kind && m.ResourceID == scope.Resource.ID {
					lv |= scopes.LevelResource
				}
			}
			return lv
		}, scopeCountNarrowWindows)
		if err != nil {
			return tr, err
		}
		tr.narrow.About = tr.narrow.About || trail.Truncated || scope.Truncated
		limit := scopeCountWindows - len(scopes.QueryWindows(tr.narrow.Windows))
		tr.inst, err = svc.InstanceVisible(view.ctx, tenant, from, to, view.private, limit)
		if errors.Is(err, scopes.ErrTooLarge) {
			tr.inst, tr.instTooBig, err = scopes.Visible{}, true, nil
		}
		if err != nil {
			return tr, err
		}
		fence := withMembership(tr.narrow.Fence, view.member, days)
		bound, _ := json.Marshal([]any{fence, tr.inst.Fence, tr.instTooBig})
		tr.fence = sha256.Sum256(bound)
		key, _ := json.Marshal([]any{tenant, scope.Scope, req.From, req.To, req.Search, req.ErrorsOnly,
			scopeAccessFence(view, days), tr.narrow.Members, tr.inst.Members, tr.instTooBig})
		tr.key = sha256.Sum256(key)
		return tr, nil
	}
	tr, err := build()
	if err != nil {
		return nil, err
	}
	if cached, ok := st.counts.get(tr.key, time.Now()); ok {
		return cached, nil
	}
	windows := logWindows(tr.narrow)
	if !tr.instTooBig {
		windows = append(windows, logWindows(tr.inst)...)
	}
	q := loghistory.ScopeQuery{Windows: windows, From: from, To: to, Search: req.Search, ErrorsOnly: req.ErrorsOnly}
	var counts [loghistory.ScopeLevels]uint64
	if err := s.scopeRead(ctx, tenant, func(ctx context.Context) error {
		var err error
		counts, err = reader.CountScope(ctx, q)
		return err
	}); err != nil {
		return nil, err
	}
	if again, err := build(); err != nil {
		return nil, err
	} else if again.fence != tr.fence || again.key != tr.key {
		return nil, errScopeChanged
	}
	scope, about := tr.scope, tr.narrow.About
	out := scopeCounts{Scope: scope.Scope}
	add := func(level string, i int, about bool) {
		n := counts[i]
		out.Counts = append(out.Counts, scopeCount{Level: level, Count: &n, About: about || n > scopeExactCount})
	}
	if scope.Resource != nil {
		add("resource", 0, about)
	}
	if scope.Environment != nil {
		add("environment", 1, about)
	}
	add("project", 2, about)
	if tr.instTooBig {
		// Too many machines to count at instance level in one read: no
		// total rather than a wrong one.
		out.Counts = append(out.Counts, scopeCount{Level: "instance", About: true})
	} else {
		add("instance", 3, about || tr.inst.About)
	}
	dropSmallerTotals(out.Counts)
	st.counts.put(tr.key, out, time.Now())
	return out, nil
}

// dropSmallerTotals is the guard of plan 5.5: a whole smaller than any of
// its parts is dropped and logged, without identifiers.
func dropSmallerTotals(counts []scopeCount) {
	var largest uint64
	for i := range counts {
		c := counts[i].Count
		if c == nil {
			continue
		}
		if *c < largest {
			slog.Warn("hosting scopes: dropped a count total smaller than its part", "level", counts[i].Level)
			counts[i].Count = nil
			continue
		}
		largest = *c
	}
}

func (s *Server) scopeInstanceCount(ctx context.Context, tenant string, svc *scopes.Service, req scopeReadRequest) (any, error) {
	if scopeRetentionRefused(ctx, tenant) {
		return nil, errScopeRetention
	}
	reader, days, err := s.scopeLogs(ctx, tenant)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	from, to := scopeLogWindow(req, now, now, days)
	v, err := s.scopeLogVisible(ctx, nil, tenant, svc, req, from, to, true, scopes.MaxCountWindows, days)
	if err != nil {
		return nil, err
	}
	q := loghistory.ScopeQuery{Windows: logWindows(v.visible), From: from, To: to, Search: req.Search, ErrorsOnly: req.ErrorsOnly}
	var counts [loghistory.ScopeLevels]uint64
	if err := s.scopeRead(ctx, tenant, func(ctx context.Context) error {
		var err error
		counts, err = reader.CountScope(ctx, q)
		return err
	}); err != nil {
		return nil, err
	}
	if again, err := s.scopeLogVisible(ctx, nil, tenant, svc, req, from, to, true, scopes.MaxCountWindows, days); err != nil {
		return nil, err
	} else if again.fence != v.fence {
		return nil, errScopeChanged
	}
	n := counts[3]
	return scopeCounts{Scope: v.resolved.Scope, Counts: []scopeCount{{Level: "instance", Count: &n, About: v.visible.About || n > scopeExactCount}}}, nil
}

type scopeActivityPage struct {
	Scope  scopes.Echo         `json:"scope"`
	Rows   []projects.Activity `json:"rows"`
	Before string              `json:"before,omitempty"`
}

type activityToken struct {
	At int64  `json:"t"`
	ID string `json:"i"`
}

// scopeActivity is the merged activity feed. It is not machine output and
// follows the environment overview's rules, including an empty feed under
// zero retention.
func (s *Server) scopeActivity(ctx context.Context, r *http.Request, tenant string, svc *scopes.Service, req scopeReadRequest) (any, error) {
	store := s.sandboxApps.Projects
	cellCtx := s.scopeBucketCell(ctx, r, tenant)
	resolved, err := svc.Resolve(cellCtx, tenant, req.ref(), scopes.Window{From: time.Now().Add(-time.Hour)})
	if err != nil {
		return nil, err
	}
	sc := projects.ActivityScope{Project: resolved.Project.ID}
	if resolved.Environment != nil {
		sc.Environment = resolved.Environment.ID
	}
	if resolved.Resource != nil {
		sc.Kind, sc.ResourceID, sc.ComponentID = resolved.Resource.Kind, resolved.Resource.ID, resolved.Resource.ComponentID
	}
	if req.Before != "" {
		raw, err := base64.RawURLEncoding.DecodeString(req.Before)
		var t activityToken
		if err != nil || json.Unmarshal(raw, &t) != nil || t.At <= 0 || t.ID == "" || len(t.ID) > 64 {
			return nil, projects.ErrInvalid
		}
		sc.Before = &projects.ActivityCursor{At: time.Unix(0, t.At).UTC(), ID: t.ID}
	}
	var access projects.ProductAccess
	if store.Products != nil {
		access, _ = store.Products.Authorize(ctx, tenant)
	}
	page, err := store.ScopeActivity(ctx, tenant, sc, access, scopes.BucketCell(cellCtx))
	if err != nil {
		return nil, err
	}
	out := scopeActivityPage{Scope: resolved.Scope, Rows: page.Rows}
	if page.Next != nil {
		raw, _ := json.Marshal(activityToken{At: page.Next.At.UnixNano(), ID: page.Next.ID})
		out.Before = base64.RawURLEncoding.EncodeToString(raw)
	}
	return out, nil
}

type scopeMetricsPage struct {
	Scope scopes.Echo `json:"scope"`
	Range string      `json:"range"`
	From  time.Time   `json:"from"`
	To    time.Time   `json:"to"`
	scopes.Metrics
}

// scopeMetrics returns the one chart's series and marks, and the numbers of
// visible machines. It returns machine metrics, so it refuses under zero
// retention and re-checks the reader like a log route.
func (s *Server) scopeMetrics(ctx context.Context, r *http.Request, tenant string, svc *scopes.Service, req scopeReadRequest) (any, error) {
	view, err := s.machineScopeView(ctx, tenant, "sandboxes.read")
	if err != nil {
		return nil, err
	}
	span := scopeDefaultWindow
	if req.Range == "7d" {
		span = 7 * 24 * time.Hour
	}
	to := time.Now().UTC().Truncate(time.Second)
	from := to.Add(-span)
	resolved, err := svc.Resolve(s.scopeBucketCell(view.ctx, r, tenant), tenant, req.ref(), scopes.Window{From: from, To: to})
	if err != nil {
		return nil, err
	}
	visible, err := svc.Windows(view.ctx, tenant, resolved.Members, from, to, view.private, nil)
	if err != nil {
		return nil, err
	}
	m, err := svc.Metrics(view.ctx, tenant, resolved, from, to, visible)
	if err != nil {
		return nil, err
	}
	rng := req.Range
	if rng == "" {
		rng = "24h"
	}
	return scopeMetricsPage{Scope: resolved.Scope, Range: rng, From: from, To: to, Metrics: m}, nil
}

type scopeUsagePage struct {
	Scope     scopes.Echo `json:"scope"`
	Available bool        `json:"available"`
	// FullView is the caller's own right to every row the ledger can hold.
	// It is decided before any row is read and never from what was found, so
	// it tells nobody that something is hidden. Without it the console must
	// not say that nothing was billed.
	FullView bool `json:"full_view"`
	Usage    any  `json:"usage"`
}

// scopeUsage reads the ledger for the resolved project, environment and
// component. Amounts are attributed by each ledger row's own project and
// environment (R3); ledger rows are never picked by member resource ids.
// The ledger already hides private machines' costs from members.
func (s *Server) scopeUsage(ctx context.Context, r *http.Request, tenant string, svc *scopes.Service, req scopeReadRequest) (any, error) {
	resolved, err := svc.Resolve(s.scopeBucketCell(ctx, r, tenant), tenant, req.ref(), scopes.Window{From: time.Now().Add(-time.Hour)})
	if err != nil {
		return nil, err
	}
	out := scopeUsagePage{Scope: resolved.Scope}
	if !s.HostingUsageEnabled(tenant) {
		return out, nil
	}
	access := projects.Access(ctx, tenant)
	d, _ := entryaccess.RequestDecision(ctx)
	d, verified := d.AwaitVerified(ctx, tenant)
	if !access.Read || !verified {
		return nil, projects.ErrForbidden
	}
	out.FullView = s.hostingUsage.ledger.FullView(ctx, tenant)
	q := usage.Query{ProjectID: resolved.Project.ID, Month: req.Month}
	if resolved.Environment != nil {
		if resolved.Environment.Kind != "production" {
			// The ledger bills Production only: another environment has
			// no usage, which is an empty answer, not a missing scope.
			out.Available = true
			return out, nil
		}
		q.EnvironmentID = resolved.Environment.ID
	}
	if resolved.Resource != nil {
		if !slices.Contains([]string{"app", "worker", "sandbox", "postgres", "redis"}, resolved.Resource.Kind) {
			// The ledger covers machines only.
			out.Available = true
			return out, nil
		}
		q.ComponentID = resolved.Resource.ComponentID
	}
	result, err := s.readHostingUsage(ctx, tenant, d, access, usageRequest{query: q})
	if errors.Is(err, errUsageChanged) {
		return nil, errScopeChanged
	}
	if errors.Is(err, projects.ErrNotFound) {
		// The scope resolved above, so the ledger has no rows for it yet
		// (no Production placement, nothing billed): empty, not missing.
		out.Available = true
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	out.Available, out.Usage = true, result
	return out, nil
}
