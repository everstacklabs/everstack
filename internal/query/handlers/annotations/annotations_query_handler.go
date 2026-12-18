package annotations

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// ---------------------------------------------------------------------------
// Read Models
// ---------------------------------------------------------------------------

// QueueReadModel maps to the annotation_queues table.
type QueueReadModel struct {
	Total              int32          `db:"total" json:"-"`
	ItemsInProgress    int32          `db:"items_in_progress" json:"items_in_progress"`
	ItemsSkipped       int32          `db:"items_skipped" json:"items_skipped"`
	ID                 string         `db:"id" json:"id"`
	TenantID           string         `db:"tenant_id" json:"tenant_id"`
	Name               string         `db:"name" json:"name"`
	Description        sql.NullString `db:"description" json:"description"`
	Status             string         `db:"status" json:"status"`
	ScoreConfigIDs     pq.StringArray `db:"score_config_ids" json:"score_config_ids"`
	AssignmentMode     string         `db:"assignment_mode" json:"assignment_mode"`
	Annotators         pq.StringArray `db:"annotators" json:"annotators"`
	AutoPopulateConfig []byte         `db:"auto_populate_config" json:"auto_populate_config"`
	ItemsPending       int32          `db:"items_pending" json:"items_pending"`
	ItemsCompleted     int32          `db:"items_completed" json:"items_completed"`
	CreatedAt          string         `db:"created_at" json:"created_at"`
	UpdatedAt          string         `db:"updated_at" json:"updated_at"`
}

// QueueItemReadModel maps to the annotation_queue_items table.
type QueueItemReadModel struct {
	Total          int32          `db:"total" json:"-"`
	EvalRunID      string         `db:"eval_run_id" json:"eval_run_id"`
	EvalRunItemID  string         `db:"eval_run_item_id" json:"eval_run_item_id"`
	ReviewRevision int32          `db:"review_revision" json:"review_revision"`
	Scores         []byte         `db:"scores" json:"scores"`
	ID             string         `db:"id" json:"id"`
	QueueID        string         `db:"queue_id" json:"queue_id"`
	TenantID       string         `db:"tenant_id" json:"tenant_id"`
	TraceID        string         `db:"trace_id" json:"trace_id"`
	ObservationID  sql.NullString `db:"observation_id" json:"observation_id"`
	AssignedTo     sql.NullString `db:"assigned_to" json:"assigned_to"`
	AssignedAt     sql.NullTime   `db:"assigned_at" json:"assigned_at"`
	Status         string         `db:"status" json:"status"`
	Priority       int32          `db:"priority" json:"priority"`
	CompletedBy    sql.NullString `db:"completed_by" json:"completed_by"`
	CompletedAt    sql.NullTime   `db:"completed_at" json:"completed_at"`
	CreatedAt      string         `db:"created_at" json:"created_at"`
	UpdatedAt      string         `db:"updated_at" json:"updated_at"`
}

// QueueStatsReadModel holds aggregate queue statistics.
type QueueStatsReadModel struct {
	QueueID         string `db:"queue_id" json:"queue_id"`
	TotalItems      int32  `db:"total_items" json:"total_items"`
	PendingItems    int32  `db:"pending_items" json:"pending_items"`
	InProgressItems int32  `db:"in_progress_items" json:"in_progress_items"`
	CompletedItems  int32  `db:"completed_items" json:"completed_items"`
	SkippedItems    int32  `db:"skipped_items" json:"skipped_items"`
}

// queueColumns feeds QueueReadModel from `annotation_queues`. The pending and
// completed counters are computed from annotation_queue_items with the same
// definitions GetQueueStats uses, so the queue list and the queue detail can
// never disagree. The stored items_pending/items_completed columns were only
// ever incremented on add and never on completion or skip.
const queueColumns = `id, tenant_id, name, description, status, score_config_ids, assignment_mode,
	annotators, auto_populate_config, created_at, updated_at,
	(SELECT COUNT(*) FROM annotation_queue_items qi
		WHERE qi.queue_id = annotation_queues.id AND qi.tenant_id = annotation_queues.tenant_id
			AND qi.status = 'pending')::int AS items_pending,
	(SELECT COUNT(*) FROM annotation_queue_items qi
		WHERE qi.queue_id = annotation_queues.id AND qi.tenant_id = annotation_queues.tenant_id
			AND qi.status = 'completed')::int AS items_completed,
 (SELECT count(*) FROM annotation_queue_items qi WHERE qi.queue_id=annotation_queues.id AND qi.tenant_id=annotation_queues.tenant_id AND qi.status='in_progress')::int AS items_in_progress,
 (SELECT count(*) FROM annotation_queue_items qi WHERE qi.queue_id=annotation_queues.id AND qi.tenant_id=annotation_queues.tenant_id AND qi.status='skipped')::int AS items_skipped`

// queueItemColumns feeds QueueItemReadModel from `annotation_queue_items`.
const queueItemColumns = `id, queue_id, tenant_id, trace_id, observation_id, assigned_to, assigned_at,
	status, priority, completed_by, completed_at, created_at, updated_at, eval_run_id, eval_run_item_id, review_revision`

const queueListColumns = `COUNT(*) OVER()::int AS total, ` + queueColumns
const itemListColumns = `COUNT(*) OVER()::int AS total, ` + queueItemColumns + `,` + itemScores

const itemScores = `COALESCE((SELECT jsonb_agg(to_jsonb(g) ORDER BY g.scorer_name,g.id)
 FROM annotation_item_scores g WHERE g.queue_item_id=annotation_queue_items.id
 AND g.tenant_id=annotation_queue_items.tenant_id),'[]'::jsonb) AS scores`

// ---------------------------------------------------------------------------
// Queries
// ---------------------------------------------------------------------------

// GetQueueByIDQuery retrieves an annotation queue by ID.
type GetQueueByIDQuery struct {
	query.BaseQuery
	ID       string `json:"id"`
	TenantID string `json:"tenant_id"`
}

func NewGetQueueByIDQuery(id, tenantID string) *GetQueueByIDQuery {
	return &GetQueueByIDQuery{
		BaseQuery: query.BaseQuery{},
		ID:        id,
		TenantID:  tenantID,
	}
}

func (q GetQueueByIDQuery) QueryType() string { return "GetAnnotationQueueByID" }
func (q GetQueueByIDQuery) Validate() error {
	if q.ID == "" {
		return fmt.Errorf("id cannot be empty")
	}
	return nil
}

// ListQueuesQuery retrieves annotation queues for a tenant.
type ListQueuesQuery struct {
	AnnotatorID string `json:"annotator_id"`
	query.BaseQuery
	TenantID string  `json:"tenant_id"`
	Status   *string `json:"status,omitempty"`
	Limit    int     `json:"limit,omitempty"`
	Offset   int     `json:"offset,omitempty"`
}

func NewListQueuesQuery(tenantID string, status *string, limit, offset int) *ListQueuesQuery {
	return &ListQueuesQuery{
		BaseQuery: query.BaseQuery{},
		TenantID:  tenantID,
		Status:    status,
		Limit:     limit,
		Offset:    offset,
	}
}

func (q ListQueuesQuery) QueryType() string { return "ListAnnotationQueues" }
func (q ListQueuesQuery) Validate() error   { return nil }

// ListQueueItemsQuery retrieves items for a given queue.
type ListQueueItemsQuery struct {
	ItemID string `json:"item_id,omitempty"`
	query.BaseQuery
	TenantID   string  `json:"tenant_id"`
	QueueID    string  `json:"queue_id"`
	Status     *string `json:"status,omitempty"`
	AssignedTo *string `json:"assigned_to,omitempty"`
	Limit      int     `json:"limit,omitempty"`
	Offset     int     `json:"offset,omitempty"`
}

func NewListQueueItemsQuery(tenantID, queueID string, status, assignedTo *string, limit, offset int) *ListQueueItemsQuery {
	return &ListQueueItemsQuery{
		BaseQuery:  query.BaseQuery{},
		TenantID:   tenantID,
		QueueID:    queueID,
		Status:     status,
		AssignedTo: assignedTo,
		Limit:      limit,
		Offset:     offset,
	}
}

func (q ListQueueItemsQuery) QueryType() string { return "ListAnnotationQueueItems" }
func (q ListQueueItemsQuery) Validate() error {
	if q.QueueID == "" {
		return fmt.Errorf("queue_id cannot be empty")
	}
	return nil
}

// GetNextItemQuery retrieves the next pending item for annotation.
type GetNextItemQuery struct {
	query.BaseQuery
	TenantID    string `json:"tenant_id"`
	QueueID     string `json:"queue_id"`
	AnnotatorID string `json:"annotator_id,omitempty"`
}

func NewGetNextItemQuery(tenantID, queueID, annotatorID string) *GetNextItemQuery {
	return &GetNextItemQuery{
		BaseQuery:   query.BaseQuery{},
		TenantID:    tenantID,
		QueueID:     queueID,
		AnnotatorID: annotatorID,
	}
}

func (q GetNextItemQuery) QueryType() string { return "GetNextAnnotationItem" }
func (q GetNextItemQuery) Validate() error {
	if q.QueueID == "" {
		return fmt.Errorf("queue_id cannot be empty")
	}
	return nil
}

// GetQueueStatsQuery retrieves aggregate statistics for a queue.
type GetQueueStatsQuery struct {
	query.BaseQuery
	TenantID string `json:"tenant_id"`
	QueueID  string `json:"queue_id"`
}

func NewGetQueueStatsQuery(tenantID, queueID string) *GetQueueStatsQuery {
	return &GetQueueStatsQuery{
		BaseQuery: query.BaseQuery{},
		TenantID:  tenantID,
		QueueID:   queueID,
	}
}

func (q GetQueueStatsQuery) QueryType() string { return "GetAnnotationQueueStats" }
func (q GetQueueStatsQuery) Validate() error {
	if q.QueueID == "" {
		return fmt.Errorf("queue_id cannot be empty")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

// GetQueueByIDHandler handles GetAnnotationQueueByID queries.
type GetQueueByIDHandler struct {
	db *sqlx.DB
}

func NewGetQueueByIDHandler(db *sqlx.DB) *GetQueueByIDHandler {
	return &GetQueueByIDHandler{db: db}
}

func (h *GetQueueByIDHandler) QueryType() string { return "GetAnnotationQueueByID" }

func (h *GetQueueByIDHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*GetQueueByIDQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetQueueByIDQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"id", qry.ID,
		"tenant_id", qry.TenantID,
		"correlation_id", correlationID,
	).Debug("executing get annotation queue by id query")

	if qry.TenantID == "" {
		return nil, fmt.Errorf("annotation queue lookup requires tenant id")
	}
	var out QueueReadModel
	err := h.db.GetContext(ctx, &out, `
		SELECT `+queueColumns+` FROM annotation_queues
		WHERE id = $1 AND tenant_id = $2
	`, qry.ID, qry.TenantID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute get annotation queue by id query")
		return nil, fmt.Errorf("failed to get annotation queue: %w", err)
	}
	return &out, nil
}

// ListQueuesHandler handles ListAnnotationQueues queries.
type ListQueuesHandler struct {
	db *sqlx.DB
}

func NewListQueuesHandler(db *sqlx.DB) *ListQueuesHandler {
	return &ListQueuesHandler{db: db}
}

func (h *ListQueuesHandler) QueryType() string { return "ListAnnotationQueues" }

func (h *ListQueuesHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*ListQueuesQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected ListQueuesQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"tenant_id", qry.TenantID,
		"correlation_id", correlationID,
	).Debug("executing list annotation queues query")

	if qry.TenantID == "" {
		return nil, fmt.Errorf("annotation queue list requires tenant id")
	}
	queryStr := `SELECT ` + queueListColumns + ` FROM annotation_queues WHERE tenant_id = $1
 AND (COALESCE(cardinality(annotators),0)=0 OR ($2<>'' AND $2=ANY(annotators)))`
	args := []interface{}{qry.TenantID, qry.AnnotatorID}
	argIndex := 3

	if qry.Status != nil {
		queryStr += fmt.Sprintf(" AND status = $%d", argIndex)
		args = append(args, *qry.Status)
		argIndex++
	}

	queryStr += " ORDER BY created_at DESC,id"

	if qry.Limit > 0 {
		queryStr += fmt.Sprintf(" LIMIT $%d", argIndex)
		args = append(args, qry.Limit)
		argIndex++
	}

	if qry.Offset > 0 {
		queryStr += fmt.Sprintf(" OFFSET $%d", argIndex)
		args = append(args, qry.Offset)
	}

	var out []QueueReadModel
	err := h.db.SelectContext(ctx, &out, queryStr, args...)
	if err != nil {
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute list annotation queues query")
		return nil, fmt.Errorf("failed to list annotation queues: %w", err)
	}

	logger.WithFields(
		"count", len(out),
	).Info("annotation_queues: list query completed")

	return out, nil
}

// ListQueueItemsHandler handles ListAnnotationQueueItems queries.
type ListQueueItemsHandler struct {
	db *sqlx.DB
}

func NewListQueueItemsHandler(db *sqlx.DB) *ListQueueItemsHandler {
	return &ListQueueItemsHandler{db: db}
}

func (h *ListQueueItemsHandler) QueryType() string { return "ListAnnotationQueueItems" }

func (h *ListQueueItemsHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*ListQueueItemsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected ListQueueItemsQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"queue_id", qry.QueueID,
		"tenant_id", qry.TenantID,
		"correlation_id", correlationID,
	).Debug("executing list annotation queue items query")

	if qry.TenantID == "" {
		return nil, fmt.Errorf("annotation queue items list requires tenant id")
	}
	queryStr := `SELECT ` + itemListColumns + ` FROM annotation_queue_items WHERE queue_id = $1 AND tenant_id = $2`
	args := []interface{}{qry.QueueID, qry.TenantID}
	argIndex := 3

	if qry.Status != nil {
		queryStr += fmt.Sprintf(" AND status = $%d", argIndex)
		args = append(args, *qry.Status)
		argIndex++
	}

	if qry.ItemID != "" {
		queryStr += fmt.Sprintf(" AND id = $%d", argIndex)
		args = append(args, qry.ItemID)
		argIndex++
	}
	if qry.AssignedTo != nil {
		queryStr += fmt.Sprintf(" AND assigned_to = $%d", argIndex)
		args = append(args, *qry.AssignedTo)
		argIndex++
	}

	queryStr += " ORDER BY priority DESC, created_at ASC,id"

	if qry.Limit > 0 {
		queryStr += fmt.Sprintf(" LIMIT $%d", argIndex)
		args = append(args, qry.Limit)
		argIndex++
	}

	if qry.Offset > 0 {
		queryStr += fmt.Sprintf(" OFFSET $%d", argIndex)
		args = append(args, qry.Offset)
	}

	var out []QueueItemReadModel
	err := h.db.SelectContext(ctx, &out, queryStr, args...)
	if err != nil {
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute list annotation queue items query")
		return nil, fmt.Errorf("failed to list annotation queue items: %w", err)
	}

	return out, nil
}

// GetNextItemHandler handles GetNextAnnotationItem queries.
type GetNextItemHandler struct {
	db *sqlx.DB
}

func NewGetNextItemHandler(db *sqlx.DB) *GetNextItemHandler {
	return &GetNextItemHandler{db: db}
}

func (h *GetNextItemHandler) QueryType() string { return "GetNextAnnotationItem" }

func (h *GetNextItemHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*GetNextItemQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetNextItemQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"queue_id", qry.QueueID,
		"tenant_id", qry.TenantID,
		"annotator_id", qry.AnnotatorID,
		"correlation_id", correlationID,
	).Debug("executing get next annotation item query")

	if qry.TenantID == "" {
		return nil, fmt.Errorf("get next annotation item requires tenant id")
	}
	if qry.AnnotatorID == "" {
		return nil, fmt.Errorf("reviewer identity is required")
	}
	// Serialize concurrent refreshes by the same reviewer, while other reviewers
	// can claim different items. Always resume their existing work first.
	tx, err := h.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "review:"+qry.TenantID+":"+qry.QueueID+":"+qry.AnnotatorID); err != nil {
		return nil, err
	}
	var out QueueItemReadModel
	err = tx.GetContext(ctx, &out, `
 WITH candidate AS (
  SELECT i.id AS claimed_id FROM annotation_queue_items i
  JOIN annotation_queues q ON q.id=i.queue_id AND q.tenant_id=i.tenant_id
  WHERE i.queue_id=$1 AND i.tenant_id=$2 AND q.status='active'
    AND (COALESCE(cardinality(q.annotators),0)=0 OR $3=ANY(q.annotators))
    AND ((i.status='in_progress' AND (i.assigned_to=$3 OR i.assigned_at < now()-interval '30 minutes'))
         OR (i.status='pending' AND (i.assigned_to='' OR i.assigned_to=$3)))
  ORDER BY (i.status='in_progress' AND i.assigned_to=$3) DESC, i.priority DESC, i.created_at, i.id
  LIMIT 1 FOR UPDATE OF i SKIP LOCKED
 )
 UPDATE annotation_queue_items SET assigned_to=$3,assigned_at=now(),status='in_progress',updated_at=now()
 FROM candidate WHERE id=claimed_id AND tenant_id=$2
 RETURNING `+queueItemColumns, qry.QueueID, qry.TenantID, qry.AnnotatorID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim review item: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetQueueStatsHandler handles GetAnnotationQueueStats queries.
type GetQueueStatsHandler struct {
	db *sqlx.DB
}

func NewGetQueueStatsHandler(db *sqlx.DB) *GetQueueStatsHandler {
	return &GetQueueStatsHandler{db: db}
}

func (h *GetQueueStatsHandler) QueryType() string { return "GetAnnotationQueueStats" }

func (h *GetQueueStatsHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*GetQueueStatsQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetQueueStatsQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"queue_id", qry.QueueID,
		"tenant_id", qry.TenantID,
		"correlation_id", correlationID,
	).Debug("executing get annotation queue stats query")

	if qry.TenantID == "" {
		return nil, fmt.Errorf("annotation queue stats requires tenant id")
	}
	var stats QueueStatsReadModel
	err := h.db.GetContext(ctx, &stats, `
		SELECT
			$1::varchar AS queue_id,
			COUNT(*)::int AS total_items,
			COUNT(*) FILTER (WHERE status = 'pending')::int AS pending_items,
			COUNT(*) FILTER (WHERE status = 'in_progress')::int AS in_progress_items,
			COUNT(*) FILTER (WHERE status = 'completed')::int AS completed_items,
			COUNT(*) FILTER (WHERE status = 'skipped')::int AS skipped_items
		FROM annotation_queue_items
		WHERE queue_id = $1 AND tenant_id = $2
	`, qry.QueueID, qry.TenantID)
	if err != nil {
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute get annotation queue stats query")
		return nil, fmt.Errorf("failed to get annotation queue stats: %w", err)
	}

	return &stats, nil
}
