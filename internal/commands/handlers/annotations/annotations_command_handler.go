package annotations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"

	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

var ErrAnnotationItemPermissionDenied = database.ErrReviewAccess

// ErrNotFound reports that the command's target (a queue or a score config)
// does not exist for the caller's tenant. Another tenant's row is reported
// the same way as a missing one so the response does not reveal that the id
// exists.
var ErrNotFound = errors.New("not found")

// requireQueueOwned returns ErrNotFound unless the queue exists for tenantID.
// With no database (in-memory mode, unit tests) the check is skipped; the
// tenant-scoped projections remain the guard there.
func (h *AnnotationsCommandHandler) requireQueueOwned(ctx context.Context, queueID, tenantID string) error {
	if h.db == nil {
		return nil
	}
	if queueID == "" || tenantID == "" {
		return fmt.Errorf("annotation queue %w", ErrNotFound)
	}
	var exists bool
	if err := h.db.GetContext(ctx, &exists,
		`SELECT EXISTS (SELECT 1 FROM annotation_queues WHERE id = $1 AND tenant_id = $2)`, queueID, tenantID); err != nil {
		return fmt.Errorf("check annotation queue ownership: %w", err)
	}
	if !exists {
		return fmt.Errorf("annotation queue %w", ErrNotFound)
	}
	return nil
}

// AnnotationsCommandHandler handles annotation queue create/update/delete commands.
type AnnotationsCommandHandler struct {
	db *sqlx.DB
}

func NewAnnotationsCommandHandler(db ...*sqlx.DB) *AnnotationsCommandHandler {
	var handlerDB *sqlx.DB
	if len(db) > 0 {
		handlerDB = db[0]
	}
	return &AnnotationsCommandHandler{db: handlerDB}
}

func (h *AnnotationsCommandHandler) CommandType() string {
	return "CreateAnnotationQueue|UpdateAnnotationQueue|DeleteAnnotationQueue|AddItemToAnnotationQueue|AddItemsToAnnotationQueueBatch|SubmitAnnotation|SkipAnnotationItem"
}

func (h *AnnotationsCommandHandler) Handle(ctx context.Context, cmd commands.Command) ([]database.Event, error) {
	switch c := cmd.(type) {
	case *CreateQueueCommand:
		return h.handleCreateQueue(ctx, c)
	case *UpdateQueueCommand:
		return h.handleUpdateQueue(ctx, c)
	case *DeleteQueueCommand:
		return h.handleDeleteQueue(ctx, c)
	case *AddItemToQueueCommand:
		return h.handleAddItem(ctx, c)
	case *AddItemsToQueueBatchCommand:
		return h.handleAddItemsBatch(ctx, c)
	case *SubmitAnnotationCommand:
		return h.handleSubmitAnnotation(ctx, c)
	case *SkipItemCommand:
		return h.handleSkipItem(ctx, c)
	default:
		return nil, fmt.Errorf("unsupported command type")
	}
}

func (h *AnnotationsCommandHandler) checkQueueSettings(ctx context.Context, tenant string, scorerIDs, members []string, config string) error {
	for _, values := range [][]string{scorerIDs, members} {
		seen := map[string]bool{}
		for _, id := range values {
			if strings.TrimSpace(id) == "" || seen[id] {
				return fmt.Errorf("%w: remove empty or duplicate IDs", database.ErrInvalidReview)
			}
			seen[id] = true
		}
	}
	if config != "" && !json.Valid([]byte(config)) {
		return fmt.Errorf("%w: invalid source filters", database.ErrInvalidReview)
	}
	if len(scorerIDs) > 0 && h.db != nil {
		var found int
		if err := h.db.GetContext(ctx, &found, `SELECT count(*) FROM score_configs WHERE tenant_id=$1 AND id=ANY($2::text[]) AND NOT is_archived`, tenant, pq.StringArray(scorerIDs)); err != nil {
			return err
		}
		if found != len(scorerIDs) {
			return fmt.Errorf("score config %w", ErrNotFound)
		}
	}
	return nil
}

func (h *AnnotationsCommandHandler) handleCreateQueue(ctx context.Context, cmd *CreateQueueCommand) ([]database.Event, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	correlationID := correlation.GetCorrelationID(ctx)
	now := time.Now()
	tenantID := cmd.TenantID
	if err := h.checkQueueSettings(ctx, tenantID, cmd.ScoreConfigIDs, cmd.Annotators, cmd.AutoPopulateConfig); err != nil {
		return nil, err
	}
	logger.WithFields(
		"command_id", cmd.ID,
		"name", cmd.Name,
		"tenant_id", tenantID,
		"user_id", cmd.UserID,
		"correlation_id", correlationID,
	).Debug("processing annotation queue create command")

	payload := map[string]interface{}{
		"id":                   cmd.ID,
		"tenant_id":            tenantID,
		"name":                 strings.TrimSpace(cmd.Name),
		"description":          cmd.Description,
		"status":               cmd.Status,
		"score_config_ids":     cmd.ScoreConfigIDs,
		"assignment_mode":      cmd.AssignmentMode,
		"annotators":           cmd.Annotators,
		"auto_populate_config": cmd.AutoPopulateConfig,
		"items_pending":        0,
		"items_completed":      0,
		"created_at":           now.Format(time.RFC3339),
		"updated_at":           now.Format(time.RFC3339),
		"correlation_id":       correlationID,
	}

	data, _ := json.Marshal(payload)
	return []database.Event{{
		ID:        uuid.New().String(),
		Type:      "annotation_queue.created",
		Stream:    "annotation_queues",
		Payload:   data,
		CreatedAt: now.Unix(),
	}}, nil
}

func (h *AnnotationsCommandHandler) handleUpdateQueue(ctx context.Context, cmd *UpdateQueueCommand) ([]database.Event, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	correlationID := correlation.GetCorrelationID(ctx)
	now := time.Now()
	tenantID := cmd.TenantID
	if err := h.requireQueueOwned(ctx, cmd.QueueID, tenantID); err != nil {
		return nil, err
	}

	logger.WithFields(
		"command_id", cmd.ID,
		"queue_id", cmd.QueueID,
		"tenant_id", tenantID,
		"user_id", cmd.UserID,
		"correlation_id", correlationID,
	).Debug("processing annotation queue update command")

	payload := map[string]interface{}{
		"id":             cmd.QueueID,
		"tenant_id":      tenantID,
		"updated_at":     now.Format(time.RFC3339),
		"correlation_id": correlationID,
	}

	config := ""
	if cmd.AutoPopulateConfig != nil {
		config = *cmd.AutoPopulateConfig
	}
	if err := h.checkQueueSettings(ctx, tenantID, cmd.ScoreConfigIDs, cmd.Annotators, config); err != nil {
		return nil, err
	}
	if cmd.Name != nil {
		if strings.TrimSpace(*cmd.Name) == "" {
			return nil, fmt.Errorf("%w: name is required", database.ErrInvalidReview)
		}
		payload["name"] = strings.TrimSpace(*cmd.Name)
	}
	if cmd.Description != nil {
		payload["description"] = *cmd.Description
	}
	if cmd.Status != nil {
		payload["status"] = *cmd.Status
	}
	if cmd.ScoreConfigIDs != nil {
		payload["score_config_ids"] = cmd.ScoreConfigIDs
	}
	if cmd.AssignmentMode != nil {
		payload["assignment_mode"] = *cmd.AssignmentMode
	}
	if cmd.Annotators != nil {
		payload["annotators"] = cmd.Annotators
	}
	if cmd.AutoPopulateConfig != nil {
		payload["auto_populate_config"] = *cmd.AutoPopulateConfig
	}

	data, _ := json.Marshal(payload)
	return []database.Event{{
		ID:        uuid.New().String(),
		Type:      "annotation_queue.updated",
		Stream:    "annotation_queues",
		Payload:   data,
		CreatedAt: now.Unix(),
	}}, nil
}

func (h *AnnotationsCommandHandler) handleDeleteQueue(ctx context.Context, cmd *DeleteQueueCommand) ([]database.Event, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	correlationID := correlation.GetCorrelationID(ctx)
	now := time.Now()
	tenantID := cmd.TenantID
	if err := h.requireQueueOwned(ctx, cmd.QueueID, tenantID); err != nil {
		return nil, err
	}

	logger.WithFields(
		"command_id", cmd.ID,
		"queue_id", cmd.QueueID,
		"tenant_id", tenantID,
		"user_id", cmd.UserID,
		"correlation_id", correlationID,
	).Debug("processing annotation queue delete command")

	payload := map[string]interface{}{
		"id":             cmd.QueueID,
		"tenant_id":      tenantID,
		"deleted_at":     now.Format(time.RFC3339),
		"correlation_id": correlationID,
	}

	data, _ := json.Marshal(payload)
	return []database.Event{{
		ID:        uuid.New().String(),
		Type:      "annotation_queue.deleted",
		Stream:    "annotation_queues",
		Payload:   data,
		CreatedAt: now.Unix(),
	}}, nil
}

func (h *AnnotationsCommandHandler) handleAddItem(ctx context.Context, cmd *AddItemToQueueCommand) ([]database.Event, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	item := BatchItem{ID: cmd.ID, TraceID: cmd.TraceID, ObservationID: cmd.ObservationID, EvalRunItemID: cmd.EvalRunItemID, Priority: cmd.Priority}
	return h.addItems(ctx, cmd.TenantID, cmd.QueueID, []BatchItem{item}, cmd.UserID)
}

func (h *AnnotationsCommandHandler) handleAddItemsBatch(ctx context.Context, cmd *AddItemsToQueueBatchCommand) ([]database.Event, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	for i := range cmd.Items {
		cmd.Items[i].ID = uuid.NewString()
	}
	return h.addItems(ctx, cmd.TenantID, cmd.QueueID, cmd.Items, cmd.UserID)
}

func (h *AnnotationsCommandHandler) addItems(ctx context.Context, tenant, queue string, items []BatchItem, actor string) ([]database.Event, error) {
	if err := h.requireQueueOwned(ctx, queue, tenant); err != nil {
		return nil, err
	}
	now := time.Now()
	payload := map[string]any{"queue_id": queue, "tenant_id": tenant, "items": items, "user_id": actor, "created_at": now, "updated_at": now, "correlation_id": correlation.GetCorrelationID(ctx)}
	// Keep the original single-item event shape for existing consumers.
	kind := "annotation_queue_items.added"
	if len(items) == 1 {
		kind = "annotation_queue_item.added"
		item := items[0]
		if item.LiveEvidence != nil {
			payload["live_evidence"] = item.LiveEvidence
		}
		payload["id"], payload["trace_id"], payload["observation_id"] = item.ID, item.TraceID, item.ObservationID
		payload["eval_run_item_id"], payload["priority"], payload["status"] = item.EvalRunItemID, item.Priority, "pending"
		delete(payload, "items")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return []database.Event{{ID: uuid.NewString(), Type: kind, Stream: "annotation_queue_items", Payload: data, CreatedAt: now.Unix()}}, nil
}

func (h *AnnotationsCommandHandler) handleSubmitAnnotation(ctx context.Context, cmd *SubmitAnnotationCommand) ([]database.Event, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	review := database.AnnotationReview{ItemID: cmd.ItemID, TenantID: cmd.TenantID, UserID: cmd.UserID, CompletedBy: cmd.CompletedBy, Status: "completed", CompletedAt: now, UpdatedAt: now, ExpectedRevision: cmd.ExpectedRevision}
	for _, score := range cmd.Scores {
		review.Scores = append(review.Scores, database.ReviewGrade{ID: uuid.NewString(), QueueItemID: cmd.ItemID, TenantID: cmd.TenantID, ScoreConfigID: score.ScoreConfigID, ScoreID: score.ScoreID, Value: score.Value, Reason: strings.TrimSpace(score.Reason), CreatedAt: now})
	}
	return h.recordReview(ctx, &review)
}

func (h *AnnotationsCommandHandler) handleSkipItem(ctx context.Context, cmd *SkipItemCommand) ([]database.Event, error) {
	if err := cmd.Validate(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	return h.recordReview(ctx, &database.AnnotationReview{ItemID: cmd.ItemID, TenantID: cmd.TenantID, UserID: cmd.UserID, SkippedBy: cmd.SkippedBy, Status: "skipped", CompletedAt: now, UpdatedAt: now})
}

func (h *AnnotationsCommandHandler) recordReview(ctx context.Context, review *database.AnnotationReview) ([]database.Event, error) {
	review.CorrelationID = correlation.GetCorrelationID(ctx)
	if err := database.ApplyAnnotationReview(ctx, h.db, review, false); err != nil {
		if errors.Is(err, database.ErrUnknownReviewScorer) {
			return nil, fmt.Errorf("score config %w", ErrNotFound)
		}
		return nil, err
	}
	data, err := json.Marshal(review)
	if err != nil {
		return nil, err
	}
	return []database.Event{{ID: uuid.NewString(), Type: "annotation_queue_item." + review.Status, Stream: "annotation_queue_items", Payload: data, CreatedAt: review.CompletedAt.Unix()}}, nil
}
