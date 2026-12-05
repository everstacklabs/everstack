package traces

import (
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/query"
	"github.com/google/uuid"
)

// maxMetricsWindow bounds the window a metrics query may ask for. Raw spans are
// kept 30 days, so nothing beyond that has data; the cap exists because the
// number of time buckets, and with it the response held in memory, grows with
// the window. A year of daily buckets is the largest series this allows.
const maxMetricsWindow = 366 * 24 * time.Hour

func validateMetricsWindow(start, end time.Time) error {
	if start.IsZero() || end.IsZero() {
		return fmt.Errorf("start_time and end_time are required")
	}
	if start.After(end) {
		return fmt.Errorf("start_time cannot be after end_time")
	}
	if end.Sub(start) > maxMetricsWindow {
		return fmt.Errorf("time range cannot exceed %d days", int(maxMetricsWindow.Hours()/24))
	}
	return nil
}

// ============================================================================
// Metrics Dashboard Query
// ============================================================================

// MetricsDashboardQuery requests aggregated dashboard KPIs
type MetricsDashboardQuery struct {
	query.BaseQuery
	StartTime    time.Time `json:"start_time"`
	EndTime      time.Time `json:"end_time"`
	Models       []string  `json:"models,omitempty"`
	Providers    []string  `json:"providers,omitempty"`
	Environments []string  `json:"environments,omitempty"`
	Kinds        []string  `json:"kinds,omitempty"`
	Compare      bool      `json:"compare,omitempty"`
}

func NewMetricsDashboardQuery(startTime, endTime time.Time, models, providers, environments []string, compare ...bool) *MetricsDashboardQuery {
	compareEnabled := len(compare) > 0 && compare[0]
	return &MetricsDashboardQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		StartTime:    startTime,
		EndTime:      endTime,
		Models:       models,
		Providers:    providers,
		Environments: environments,
		Compare:      compareEnabled,
	}
}

func (q MetricsDashboardQuery) QueryType() string { return "GetMetricsDashboard" }

func (q MetricsDashboardQuery) Validate() error {
	if err := validateMetricsWindow(q.StartTime, q.EndTime); err != nil {
		return err
	}
	return nil
}

// ============================================================================
// Metrics Time Series Query
// ============================================================================

// MetricsTimeSeriesQuery requests time-bucketed metric data
type MetricsTimeSeriesQuery struct {
	query.BaseQuery
	StartTime    time.Time `json:"start_time"`
	EndTime      time.Time `json:"end_time"`
	Metric       string    `json:"metric"`      // any metric in the engine catalog (metrics_engine.go)
	GroupBy      string    `json:"group_by"`    // a dimension valid for the metric, or ""
	Granularity  string    `json:"granularity"` // "minute", "5minute", "15minute", "hour", "6hour", "day"
	Models       []string  `json:"models,omitempty"`
	Providers    []string  `json:"providers,omitempty"`
	Environments []string  `json:"environments,omitempty"`
	Kinds        []string  `json:"kinds,omitempty"`
	Compare      bool      `json:"compare,omitempty"`
	// Limit caps the groups returned as their own series when GroupBy is set.
	Limit int `json:"limit,omitempty"`
}

func NewMetricsTimeSeriesQuery(startTime, endTime time.Time, metric, groupBy, granularity string, models, providers, environments []string, compare ...bool) *MetricsTimeSeriesQuery {
	compareEnabled := len(compare) > 0 && compare[0]
	return &MetricsTimeSeriesQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		StartTime:    startTime,
		EndTime:      endTime,
		Metric:       metric,
		GroupBy:      groupBy,
		Granularity:  granularity,
		Models:       models,
		Providers:    providers,
		Environments: environments,
		Compare:      compareEnabled,
	}
}

func (q MetricsTimeSeriesQuery) QueryType() string { return "GetMetricsTimeSeries" }

func (q MetricsTimeSeriesQuery) Validate() error {
	if err := validateMetricsWindow(q.StartTime, q.EndTime); err != nil {
		return err
	}
	if err := validateMetricQuery(q.Metric, q.GroupBy); err != nil {
		return err
	}
	validGranularities := map[string]bool{
		"":         true,
		"minute":   true,
		"5minute":  true,
		"15minute": true,
		"hour":     true,
		"6hour":    true,
		"day":      true,
	}
	if !validGranularities[q.Granularity] {
		return fmt.Errorf("invalid granularity: %s", q.Granularity)
	}
	if q.Limit < 0 {
		return fmt.Errorf("limit cannot be negative")
	}
	return nil
}

// ============================================================================
// Metrics Breakdown Query
// ============================================================================

// MetricsBreakdownQuery requests ranked grouped metrics for Top-N panels.
type MetricsBreakdownQuery struct {
	query.BaseQuery
	StartTime    time.Time `json:"start_time"`
	EndTime      time.Time `json:"end_time"`
	Metric       string    `json:"metric"`
	GroupBy      string    `json:"group_by"`
	Limit        int       `json:"limit"`
	Compare      bool      `json:"compare,omitempty"`
	Models       []string  `json:"models,omitempty"`
	Providers    []string  `json:"providers,omitempty"`
	Environments []string  `json:"environments,omitempty"`
	Kinds        []string  `json:"kinds,omitempty"`
}

func NewMetricsBreakdownQuery(startTime, endTime time.Time, metric, groupBy string, limit int, compare bool, models, providers, environments []string) *MetricsBreakdownQuery {
	if limit <= 0 {
		limit = 5
	}
	if limit > 50 {
		limit = 50
	}
	return &MetricsBreakdownQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			Limit:     limit,
		},
		StartTime:    startTime,
		EndTime:      endTime,
		Metric:       metric,
		GroupBy:      groupBy,
		Limit:        limit,
		Compare:      compare,
		Models:       models,
		Providers:    providers,
		Environments: environments,
	}
}

func (q MetricsBreakdownQuery) QueryType() string { return "GetMetricsBreakdown" }

func (q MetricsBreakdownQuery) Validate() error {
	if err := validateMetricsWindow(q.StartTime, q.EndTime); err != nil {
		return err
	}
	if q.GroupBy == "" {
		return fmt.Errorf("breakdown group_by is required")
	}
	if err := validateMetricQuery(q.Metric, q.GroupBy); err != nil {
		return err
	}
	if q.Limit < 0 || q.Limit > 50 {
		return fmt.Errorf("limit must be between 0 and 50")
	}
	return nil
}

// ============================================================================
// Session Queries
// ============================================================================

// ListSessionsQuery requests paginated session aggregations
type ListSessionsQuery struct {
	query.BaseQuery
	StartTime time.Time `json:"start_time,omitempty"`
	EndTime   time.Time `json:"end_time,omitempty"`
	UserID    string    `json:"user_id,omitempty"`
	Search    string    `json:"search,omitempty"`
	OrderBy   string    `json:"order_by,omitempty"` // "last_trace_at", "trace_count", "total_cost"
}

func NewListSessionsQuery(startTime, endTime time.Time, userID, search, orderBy string, limit, offset int) *ListSessionsQuery {
	if limit <= 0 {
		limit = 50
	}
	return &ListSessionsQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			Limit:     limit,
			Offset:    offset,
		},
		StartTime: startTime,
		EndTime:   endTime,
		UserID:    userID,
		Search:    search,
		OrderBy:   orderBy,
	}
}

func (q ListSessionsQuery) QueryType() string { return "ListTraceSessions" }

func (q ListSessionsQuery) Validate() error {
	if !q.StartTime.IsZero() && !q.EndTime.IsZero() && q.StartTime.After(q.EndTime) {
		return fmt.Errorf("start_time cannot be after end_time")
	}
	return nil
}

// GetSessionQuery requests a single session by ID
type GetSessionQuery struct {
	query.BaseQuery
	SessionID string `json:"session_id"`
}

func NewGetSessionQuery(sessionID string) *GetSessionQuery {
	return &GetSessionQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		SessionID: sessionID,
	}
}

func (q GetSessionQuery) QueryType() string { return "GetTraceSession" }

func (q GetSessionQuery) Validate() error {
	if q.SessionID == "" {
		return fmt.Errorf("session_id cannot be empty")
	}
	return nil
}

// ============================================================================
// User Queries
// ============================================================================

// ListUsersQuery requests paginated user aggregations
type ListUsersQuery struct {
	query.BaseQuery
	StartTime time.Time `json:"start_time,omitempty"`
	EndTime   time.Time `json:"end_time,omitempty"`
	Search    string    `json:"search,omitempty"`
	OrderBy   string    `json:"order_by,omitempty"` // "last_seen", "trace_count", "total_cost"
}

func NewListUsersQuery(startTime, endTime time.Time, search, orderBy string, limit, offset int) *ListUsersQuery {
	if limit <= 0 {
		limit = 50
	}
	return &ListUsersQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			Limit:     limit,
			Offset:    offset,
		},
		StartTime: startTime,
		EndTime:   endTime,
		Search:    search,
		OrderBy:   orderBy,
	}
}

func (q ListUsersQuery) QueryType() string { return "ListTraceUsers" }

func (q ListUsersQuery) Validate() error {
	if !q.StartTime.IsZero() && !q.EndTime.IsZero() && q.StartTime.After(q.EndTime) {
		return fmt.Errorf("start_time cannot be after end_time")
	}
	return nil
}

// GetUserQuery requests a single user by ID
type GetUserQuery struct {
	query.BaseQuery
	TargetUserID string `json:"target_user_id"`
}

func NewGetUserQuery(userID string) *GetUserQuery {
	return &GetUserQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		TargetUserID: userID,
	}
}

func (q GetUserQuery) QueryType() string { return "GetTraceUser" }

func (q GetUserQuery) Validate() error {
	if q.TargetUserID == "" {
		return fmt.Errorf("user_id cannot be empty")
	}
	return nil
}

// ============================================================================
// Outcome Dashboard Query (scores-backed)
// ============================================================================

// OutcomeDashboardQuery requests aggregated outcome KPIs from otel_trace_scores
type OutcomeDashboardQuery struct {
	query.BaseQuery
	StartTime time.Time `json:"start_time"`
	EndTime   time.Time `json:"end_time"`
	AgentID   string    `json:"agent_id,omitempty"`
	// GroupBy slices verdict_rates by one or more of the canonical dimensions:
	// "model", "provider", "prompt_template_id", "prompt_version", "tool_name".
	// Empty = overall only.
	GroupBy []string `json:"group_by,omitempty"`
}

// OutcomeGroupByDimensions is the canonical set of dimensions accepted by
// OutcomeDashboardQuery.GroupBy and OutcomeTimeSeriesQuery.GroupBy.
var OutcomeGroupByDimensions = map[string]bool{
	"model":              true,
	"provider":           true,
	"prompt_template_id": true,
	"prompt_version":     true,
	"tool_name":          true,
}

func NewOutcomeDashboardQuery(startTime, endTime time.Time, agentID string, groupBy ...string) *OutcomeDashboardQuery {
	return &OutcomeDashboardQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		StartTime: startTime,
		EndTime:   endTime,
		AgentID:   agentID,
		GroupBy:   groupBy,
	}
}

func (q OutcomeDashboardQuery) QueryType() string { return "GetOutcomeDashboard" }

func (q OutcomeDashboardQuery) Validate() error {
	if q.StartTime.IsZero() || q.EndTime.IsZero() {
		return fmt.Errorf("start_time and end_time are required")
	}
	if q.StartTime.After(q.EndTime) {
		return fmt.Errorf("start_time cannot be after end_time")
	}
	for _, d := range q.GroupBy {
		if !OutcomeGroupByDimensions[d] {
			return fmt.Errorf("invalid group_by dimension: %s", d)
		}
	}
	return nil
}

// ============================================================================
// Outcome Time Series Query
// ============================================================================

// OutcomeTimeSeriesQuery requests time-bucketed score data from otel_trace_scores
type OutcomeTimeSeriesQuery struct {
	query.BaseQuery
	StartTime   time.Time `json:"start_time"`
	EndTime     time.Time `json:"end_time"`
	ScoreName   string    `json:"score_name"`  // e.g. "task_completion.finished"
	Aggregation string    `json:"aggregation"` // "avg", "rate_true", "rate_false", "count"
	Granularity string    `json:"granularity"` // "minute", "hour", "day"
	AgentID     string    `json:"agent_id,omitempty"`
	// GroupBy splits the time series by one of the canonical dimensions
	// (see OutcomeGroupByDimensions). Empty = single series.
	GroupBy string `json:"group_by,omitempty"`
}

func NewOutcomeTimeSeriesQuery(startTime, endTime time.Time, scoreName, aggregation, granularity, agentID, groupBy string) *OutcomeTimeSeriesQuery {
	return &OutcomeTimeSeriesQuery{
		BaseQuery: query.BaseQuery{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		StartTime:   startTime,
		EndTime:     endTime,
		ScoreName:   scoreName,
		Aggregation: aggregation,
		Granularity: granularity,
		AgentID:     agentID,
		GroupBy:     groupBy,
	}
}

func (q OutcomeTimeSeriesQuery) QueryType() string { return "GetOutcomeTimeSeries" }

func (q OutcomeTimeSeriesQuery) Validate() error {
	if q.StartTime.IsZero() || q.EndTime.IsZero() {
		return fmt.Errorf("start_time and end_time are required")
	}
	if q.StartTime.After(q.EndTime) {
		return fmt.Errorf("start_time cannot be after end_time")
	}
	if q.ScoreName == "" {
		return fmt.Errorf("score_name is required")
	}
	validAggs := map[string]bool{"avg": true, "rate_true": true, "rate_false": true, "count": true}
	if !validAggs[q.Aggregation] {
		return fmt.Errorf("invalid aggregation: %s", q.Aggregation)
	}
	validGranularities := map[string]bool{"": true, "minute": true, "5minute": true, "hour": true, "6hour": true, "day": true}
	if !validGranularities[q.Granularity] {
		return fmt.Errorf("invalid granularity: %s", q.Granularity)
	}
	if q.GroupBy != "" && !OutcomeGroupByDimensions[q.GroupBy] {
		return fmt.Errorf("invalid group_by dimension: %s", q.GroupBy)
	}
	return nil
}
