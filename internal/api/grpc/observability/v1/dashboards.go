package v1

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	traceshandler "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracesconnect"
)

// Custom dashboards (docs/design/observability-metrics-engine.md section 4).
//
// Access rules, enforced inside every SQL statement rather than by fetching
// and then checking:
//   - callers are signed-in console users; API keys and bare tenant headers
//     are refused;
//   - every row is scoped to the caller's tenant, taken from the
//     authenticated context only;
//   - a caller sees its own dashboards and the tenant's shared ones;
//   - only the creator changes a dashboard. A workspace admin can also
//     unshare or delete a shared one, so a departed member's dashboards can be
//     cleaned up; an admin never sees or touches another user's private one.

const (
	dashboardLayoutVersion   = 1
	maxDashboardsPerUser     = 50
	maxDashboardNameRunes    = 80
	maxDashboardDescRunes    = 500
	maxDashboardsListed      = 500
	customDashboardColumns   = `id, name, description, widgets, layout_version, shared, created_by, created_at, updated_at`
	dashboardVisibleToCaller = `(shared OR (created_by = $2 AND $2 <> ''))`
	dashboardOwnedByCaller   = `(created_by = $2 AND $2 <> '')`
	// $4 is whether the caller is a verified workspace admin.
	dashboardRemovableByCaller = `((created_by = $2 AND $2 <> '') OR ($4::boolean AND shared))`
)

type customDashboardRow struct {
	ID            string    `db:"id"`
	Name          string    `db:"name"`
	Description   string    `db:"description"`
	Widgets       []byte    `db:"widgets"`
	LayoutVersion int32     `db:"layout_version"`
	Shared        bool      `db:"shared"`
	CreatedBy     string    `db:"created_by"`
	CreatedAt     time.Time `db:"created_at"`
	UpdatedAt     time.Time `db:"updated_at"`
}

// dashboardCaller is who is asking.
type dashboardCaller struct {
	tenantID string
	userID   string
	admin    bool
}

// dashboardCallerFrom resolves the caller: a signed-in person whose tenant is
// bound to that sign-in. API keys (including a key forwarded alongside a
// session) and bare tenant headers are refused. The refusal is
// PermissionDenied, never Unauthenticated, which the console treats as a lost
// session.
func dashboardCallerFrom(ctx context.Context) (dashboardCaller, error) {
	if !contextkeys.HasVerifiedTenantPrincipal(ctx) || !contextkeys.IsDashboardUser(ctx) {
		return dashboardCaller{}, connect.NewError(connect.CodePermissionDenied, errors.New("custom dashboards are available to signed-in console users only"))
	}
	return dashboardCaller{
		tenantID: contextkeys.GetTenantID(ctx),
		userID:   contextkeys.GetAuthenticatedUserID(ctx),
		admin:    contextkeys.IsVerifiedOrgAdmin(ctx),
	}, nil
}

// gate applies the custom_dashboards feature check to one call.
func (s *Server) gate(ctx context.Context, procedure string) error {
	if s.dashboardGate == nil {
		return nil
	}
	return s.dashboardGate(ctx, procedure)
}

// dashboardInternal logs a storage failure and returns a generic error, so
// driver text never reaches the client.
func dashboardInternal(op string, err error) error {
	logger.WithError(err).Error("custom dashboards: " + op)
	return connect.NewError(connect.CodeInternal, errors.New("the dashboard could not be saved or read; try again"))
}

// hasControlChars reports characters a name or title must not hold. Postgres
// rejects NUL outright, and the rest have no business in a label; newlines
// and tabs are allowed where allowMultiline is set (descriptions).
func hasControlChars(s string, allowMultiline bool) bool {
	for _, r := range s {
		if allowMultiline && (r == '\n' || r == '\t' || r == '\r') {
			continue
		}
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func (s *Server) dashboardsDB() error {
	if s.db == nil {
		return connect.NewError(connect.CodeUnavailable, errors.New("dashboard storage is not configured on this gateway"))
	}
	return nil
}

// parseDashboardID rejects anything that is not a UUID before it reaches SQL.
func parseDashboardID(id string) (string, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("id must be a dashboard id"))
	}
	return parsed.String(), nil
}

// storedWidget is the stored form of a widget (layout_version 1). It is spelled
// out rather than derived from the proto so a proto change can never silently
// change rows already on disk.
type storedWidget struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Viz     string   `json:"viz"`
	Size    string   `json:"size,omitempty"`
	Metrics []string `json:"metrics,omitempty"`
	GroupBy string   `json:"group_by,omitempty"`
	Limit   int32    `json:"limit,omitempty"`
	Compare bool     `json:"compare,omitempty"`
	Large   bool     `json:"large,omitempty"`
	Drill   string   `json:"drill,omitempty"`
	Stats   []string `json:"stats,omitempty"`
	SortBy  string   `json:"sort_by,omitempty"`
}

func encodeWidgets(widgets []*tracespb.DashboardWidget) ([]byte, error) {
	out := make([]storedWidget, 0, len(widgets))
	for _, w := range widgets {
		out = append(out, storedWidget{
			ID: w.GetId(), Title: w.GetTitle(), Viz: w.GetViz(), Size: w.GetSize(),
			Metrics: w.GetMetrics(), GroupBy: w.GetGroupBy(), Limit: w.GetLimit(),
			Compare: w.GetCompare(), Large: w.GetLarge(), Drill: w.GetDrill(), Stats: w.GetStats(),
			SortBy: w.GetSortBy(),
		})
	}
	return json.Marshal(out)
}

func decodeWidgets(raw []byte) ([]*tracespb.DashboardWidget, error) {
	var stored []storedWidget
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &stored); err != nil {
			return nil, err
		}
	}
	out := make([]*tracespb.DashboardWidget, 0, len(stored))
	for _, w := range stored {
		out = append(out, &tracespb.DashboardWidget{
			Id: w.ID, Title: w.Title, Viz: w.Viz, Size: w.Size,
			Metrics: w.Metrics, GroupBy: w.GroupBy, Limit: w.Limit,
			Compare: w.Compare, Large: w.Large, Drill: w.Drill, Stats: w.Stats,
			SortBy: w.SortBy,
		})
	}
	return out, nil
}

func (r *customDashboardRow) toProto(caller dashboardCaller) (*tracespb.CustomDashboard, error) {
	widgets, err := decodeWidgets(r.Widgets)
	if err != nil {
		return nil, fmt.Errorf("decode widgets of dashboard %s: %w", r.ID, err)
	}
	owns := caller.userID != "" && r.CreatedBy == caller.userID
	return &tracespb.CustomDashboard{
		Id:            r.ID,
		Name:          r.Name,
		Description:   r.Description,
		Widgets:       widgets,
		Shared:        r.Shared,
		CreatedBy:     r.CreatedBy,
		CreatedAt:     timestamppb.New(r.CreatedAt),
		UpdatedAt:     timestamppb.New(r.UpdatedAt),
		CanEdit:       owns,
		CanDelete:     owns || (caller.admin && r.Shared),
		LayoutVersion: r.LayoutVersion,
	}, nil
}

func validateDashboardName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxDashboardNameRunes {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("name must be 1 to %d characters", maxDashboardNameRunes))
	}
	if hasControlChars(name, false) {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("name cannot contain control characters"))
	}
	return name, nil
}

func validateDashboardDescription(desc string) (string, error) {
	desc = strings.TrimSpace(desc)
	if utf8.RuneCountInString(desc) > maxDashboardDescRunes {
		return "", connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("description can be at most %d characters", maxDashboardDescRunes))
	}
	if hasControlChars(desc, true) {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("description cannot contain control characters"))
	}
	return desc, nil
}

func validateWidgets(widgets []*tracespb.DashboardWidget) error {
	specs := make([]traceshandler.DashboardWidgetSpec, 0, len(widgets))
	for _, w := range widgets {
		if w == nil {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("widget is empty"))
		}
		specs = append(specs, traceshandler.DashboardWidgetSpec{
			ID:      w.GetId(),
			Title:   w.GetTitle(),
			Viz:     w.GetViz(),
			Size:    w.GetSize(),
			Metrics: w.GetMetrics(),
			GroupBy: w.GetGroupBy(),
			Limit:   w.GetLimit(),
			Drill:   w.GetDrill(),
			Stats:   w.GetStats(),
			SortBy:  w.GetSortBy(),
		})
	}
	if err := traceshandler.ValidateDashboardWidgets(specs); err != nil {
		return connect.NewError(connect.CodeInvalidArgument, err)
	}
	return nil
}

// ListCustomDashboards returns the caller's dashboards and the tenant's shared
// ones, most recently updated first.
func (s *Server) ListCustomDashboards(
	ctx context.Context,
	_ *connect.Request[tracespb.ListCustomDashboardsRequest],
) (*connect.Response[tracespb.ListCustomDashboardsResponse], error) {
	caller, err := dashboardCallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.dashboardsDB(); err != nil {
		return nil, err
	}

	var rows []customDashboardRow
	if err := s.db.SelectContext(ctx, &rows,
		`SELECT `+customDashboardColumns+` FROM custom_dashboards
		 WHERE tenant_id = $1 AND `+dashboardVisibleToCaller+`
		 ORDER BY updated_at DESC, id
		 LIMIT $3`,
		caller.tenantID, caller.userID, maxDashboardsListed,
	); err != nil {
		return nil, dashboardInternal("list dashboards", err)
	}

	out := make([]*tracespb.CustomDashboard, 0, len(rows))
	for i := range rows {
		d, err := rows[i].toProto(caller)
		if err != nil {
			return nil, dashboardInternal("read dashboard", err)
		}
		out = append(out, d)
	}
	return connect.NewResponse(&tracespb.ListCustomDashboardsResponse{
		Dashboards: out,
		CanCreate:  s.gate(ctx, tracesconnect.ObservabilityServiceCreateCustomDashboardProcedure) == nil,
	}), nil
}

// GetCustomDashboard returns one dashboard the caller may see. Another user's
// private dashboard and another tenant's are both NotFound.
func (s *Server) GetCustomDashboard(
	ctx context.Context,
	req *connect.Request[tracespb.GetCustomDashboardRequest],
) (*connect.Response[tracespb.GetCustomDashboardResponse], error) {
	caller, err := dashboardCallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseDashboardID(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.dashboardsDB(); err != nil {
		return nil, err
	}
	d, err := s.fetchVisibleDashboard(ctx, caller, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&tracespb.GetCustomDashboardResponse{Dashboard: d}), nil
}

func (s *Server) fetchVisibleDashboard(ctx context.Context, caller dashboardCaller, id string) (*tracespb.CustomDashboard, error) {
	var row customDashboardRow
	err := s.db.GetContext(ctx, &row,
		`SELECT `+customDashboardColumns+` FROM custom_dashboards
		 WHERE tenant_id = $1 AND `+dashboardVisibleToCaller+` AND id = $3`,
		caller.tenantID, caller.userID, id,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("dashboard not found"))
	}
	if err != nil {
		return nil, dashboardInternal("get dashboard", err)
	}
	d, err := row.toProto(caller)
	if err != nil {
		return nil, dashboardInternal("read dashboard", err)
	}
	return d, nil
}

// CreateCustomDashboard stores a new dashboard owned by the caller.
func (s *Server) CreateCustomDashboard(
	ctx context.Context,
	req *connect.Request[tracespb.CreateCustomDashboardRequest],
) (*connect.Response[tracespb.CreateCustomDashboardResponse], error) {
	caller, err := dashboardCallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.gate(ctx, req.Spec().Procedure); err != nil {
		return nil, err
	}
	name, err := validateDashboardName(req.Msg.GetName())
	if err != nil {
		return nil, err
	}
	desc, err := validateDashboardDescription(req.Msg.GetDescription())
	if err != nil {
		return nil, err
	}
	if err := validateWidgets(req.Msg.GetWidgets()); err != nil {
		return nil, err
	}
	widgets, err := encodeWidgets(req.Msg.GetWidgets())
	if err != nil {
		return nil, dashboardInternal("encode widgets", err)
	}
	if err := s.dashboardsDB(); err != nil {
		return nil, err
	}

	// The cap guards against runaway creation, not concurrency; two parallel
	// creates at the limit may both pass, which is harmless.
	var owned int
	if err := s.db.GetContext(ctx, &owned,
		`SELECT count(*) FROM custom_dashboards WHERE tenant_id = $1 AND created_by = $2`,
		caller.tenantID, caller.userID,
	); err != nil {
		return nil, dashboardInternal("count dashboards", err)
	}
	if owned >= maxDashboardsPerUser {
		return nil, connect.NewError(connect.CodeResourceExhausted, fmt.Errorf("you can have at most %d dashboards; delete one to create another", maxDashboardsPerUser))
	}

	id := uuid.NewString()
	var row customDashboardRow
	if err := s.db.GetContext(ctx, &row,
		`INSERT INTO custom_dashboards (id, tenant_id, name, description, widgets, layout_version, shared, created_by, created_at, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW(), NOW())
		 RETURNING `+customDashboardColumns,
		id, caller.tenantID, name, desc, widgets, dashboardLayoutVersion, req.Msg.GetShared(), caller.userID,
	); err != nil {
		return nil, dashboardInternal("insert dashboard", err)
	}
	d, err := row.toProto(caller)
	if err != nil {
		return nil, dashboardInternal("read dashboard", err)
	}
	return connect.NewResponse(&tracespb.CreateCustomDashboardResponse{Dashboard: d}), nil
}

// isUnshareOnly reports whether an update does nothing but stop sharing. That
// is a privacy action: it is not behind the feature gate, and a workspace
// admin may do it to someone else's shared dashboard.
func isUnshareOnly(m *tracespb.UpdateCustomDashboardRequest) bool {
	return m.Shared != nil && !m.GetShared() && m.Name == nil && m.Description == nil && m.Widgets == nil
}

// UpdateCustomDashboard changes the fields that are set. Only the creator can
// change a dashboard, except that a workspace admin can unshare a shared one.
func (s *Server) UpdateCustomDashboard(
	ctx context.Context,
	req *connect.Request[tracespb.UpdateCustomDashboardRequest],
) (*connect.Response[tracespb.UpdateCustomDashboardResponse], error) {
	caller, err := dashboardCallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	unshareOnly := isUnshareOnly(req.Msg)
	if !unshareOnly {
		if err := s.gate(ctx, req.Spec().Procedure); err != nil {
			return nil, err
		}
	}
	id, err := parseDashboardID(req.Msg.GetId())
	if err != nil {
		return nil, err
	}

	// $1 tenant, $2 caller, $3 id, then $4 admin only when the rule reads it
	// (Postgres rejects a bound parameter it cannot type); changed fields
	// follow. Column names are fixed strings here, never taken from the
	// request.
	allowed := dashboardOwnedByCaller
	args := []interface{}{caller.tenantID, caller.userID, id}
	if unshareOnly {
		allowed = dashboardRemovableByCaller
		args = append(args, caller.admin)
	}
	sets := []string{"updated_at = NOW()"}
	set := func(column string, value interface{}) {
		args = append(args, value)
		sets = append(sets, fmt.Sprintf("%s = $%d", column, len(args)))
	}
	if req.Msg.Name != nil {
		name, err := validateDashboardName(req.Msg.GetName())
		if err != nil {
			return nil, err
		}
		set("name", name)
	}
	if req.Msg.Description != nil {
		desc, err := validateDashboardDescription(req.Msg.GetDescription())
		if err != nil {
			return nil, err
		}
		set("description", desc)
	}
	if req.Msg.Widgets != nil {
		if err := validateWidgets(req.Msg.GetWidgets().GetWidgets()); err != nil {
			return nil, err
		}
		widgets, err := encodeWidgets(req.Msg.GetWidgets().GetWidgets())
		if err != nil {
			return nil, dashboardInternal("encode widgets", err)
		}
		set("widgets", widgets)
		set("layout_version", dashboardLayoutVersion)
	}
	if req.Msg.Shared != nil {
		set("shared", req.Msg.GetShared())
	}
	if err := s.dashboardsDB(); err != nil {
		return nil, err
	}

	var row customDashboardRow
	err = s.db.GetContext(ctx, &row,
		`UPDATE custom_dashboards SET `+strings.Join(sets, ", ")+`
		 WHERE tenant_id = $1 AND `+allowed+` AND id = $3
		 RETURNING `+customDashboardColumns,
		args...,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, s.notOwnedError(ctx, caller, id)
	}
	if err != nil {
		return nil, dashboardInternal("update dashboard", err)
	}
	d, err := row.toProto(caller)
	if err != nil {
		return nil, dashboardInternal("read dashboard", err)
	}
	return connect.NewResponse(&tracespb.UpdateCustomDashboardResponse{Dashboard: d}), nil
}

// DeleteCustomDashboard removes a dashboard: the creator's own, or a shared one
// for a workspace admin. It is not behind the feature gate, so a workspace
// that loses the feature can still clean up what it built.
func (s *Server) DeleteCustomDashboard(
	ctx context.Context,
	req *connect.Request[tracespb.DeleteCustomDashboardRequest],
) (*connect.Response[tracespb.DeleteCustomDashboardResponse], error) {
	caller, err := dashboardCallerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseDashboardID(req.Msg.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.dashboardsDB(); err != nil {
		return nil, err
	}

	res, err := s.db.ExecContext(ctx,
		`DELETE FROM custom_dashboards WHERE tenant_id = $1 AND `+dashboardRemovableByCaller+` AND id = $3`,
		caller.tenantID, caller.userID, id, caller.admin,
	)
	if err != nil {
		return nil, dashboardInternal("delete dashboard", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return nil, s.notOwnedError(ctx, caller, id)
	}
	return connect.NewResponse(&tracespb.DeleteCustomDashboardResponse{}), nil
}

// notOwnedError explains a write that matched no row. The write itself was
// already refused by its own WHERE clause; this read only picks the message:
// a dashboard the caller can see but did not create is PermissionDenied,
// anything else is NotFound, so a private dashboard's existence never leaks.
func (s *Server) notOwnedError(ctx context.Context, caller dashboardCaller, id string) error {
	var visible bool
	err := s.db.GetContext(ctx, &visible,
		`SELECT EXISTS (SELECT 1 FROM custom_dashboards WHERE tenant_id = $1 AND `+dashboardVisibleToCaller+` AND id = $3)`,
		caller.tenantID, caller.userID, id,
	)
	if err == nil && visible {
		return connect.NewError(connect.CodePermissionDenied, errors.New("only the person who created this dashboard can change it"))
	}
	return connect.NewError(connect.CodeNotFound, errors.New("dashboard not found"))
}
