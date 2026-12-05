package scores

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/retention"
	pkgdb "github.com/everstacklabs/everstack/pkg/database"
	"github.com/google/uuid"
)

// Recorder handles recording scores to ClickHouse
type Recorder struct {
	db *sql.DB
}

// NewRecorder creates a new score recorder
func NewRecorder(db *sql.DB) *Recorder {
	return &Recorder{db: db}
}

// Record saves a score to the database
func (r *Recorder) Record(ctx context.Context, score *Score) error {
	if retention.Enabled(ctx) {
		return retention.ErrContentPersistence
	}
	if err := score.Validate(); err != nil {
		return fmt.Errorf("invalid score: %w", err)
	}

	// Generate ID if not set
	if score.ID == "" {
		score.ID = uuid.New().String()
	}
	if score.TenantID == "" {
		score.TenantID = pkgdb.TenantSchemaFromContext(ctx)
	}
	if score.TenantID == "" {
		return ErrNoTenant
	}

	// Ensure timestamps are set
	now := time.Now()
	if score.Timestamp.IsZero() {
		score.Timestamp = now
	}
	if score.CreatedAt.IsZero() {
		score.CreatedAt = now
	}
	if score.UpdatedAt.IsZero() {
		score.UpdatedAt = now
	}

	// Serialize metadata
	var metadataJSON string
	if len(score.Metadata) > 0 {
		if data, err := json.Marshal(score.Metadata); err == nil {
			metadataJSON = string(data)
		}
	}

	// Insert into ClickHouse
	query := `
		INSERT INTO otel_trace_scores (
			ScoreId, TraceId, ObservationId, Timestamp, CreatedAt, UpdatedAt,
			Name, Source, DataType,
			NumericValue, StringValue, BooleanValue,
			Comment, AuthorUserId, ConfigId, QueueId, Metadata, Environment, TenantId
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	_, err := r.db.ExecContext(ctx, query,
		score.ID,
		score.TraceID,
		score.ObservationID,
		score.Timestamp,
		score.CreatedAt,
		score.UpdatedAt,
		score.Name,
		string(score.Source),
		string(score.DataType),
		score.NumericValue,
		score.StringValue,
		boolToUint8(score.BooleanValue),
		score.Comment,
		score.AuthorUserID,
		score.ConfigID,
		score.QueueID,
		metadataJSON,
		score.Environment,
		score.TenantID,
	)

	if err != nil {
		logger.WithFields(
			"score_id", score.ID,
			"trace_id", score.TraceID,
			"error", err.Error(),
		).Error("failed to record score")
		return fmt.Errorf("failed to insert score: %w", err)
	}

	logger.WithFields(
		"score_id", score.ID,
		"trace_id", score.TraceID,
		"name", score.Name,
		"source", score.Source,
	).Debug("score recorded successfully")

	return nil
}

// RecordBatch records multiple scores in a single transaction
func (r *Recorder) RecordBatch(ctx context.Context, scores []*Score) error {
	if retention.Enabled(ctx) {
		return retention.ErrContentPersistence
	}
	if len(scores) == 0 {
		return nil
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO otel_trace_scores (
			ScoreId, TraceId, ObservationId, Timestamp, CreatedAt, UpdatedAt,
			Name, Source, DataType,
			NumericValue, StringValue, BooleanValue,
			Comment, AuthorUserId, ConfigId, QueueId, Metadata, Environment, TenantId
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()

	for _, score := range scores {
		if err := score.Validate(); err != nil {
			return fmt.Errorf("invalid score in batch: %w", err)
		}

		if score.ID == "" {
			score.ID = uuid.New().String()
		}
		if score.TenantID == "" {
			score.TenantID = pkgdb.TenantSchemaFromContext(ctx)
		}
		if score.TenantID == "" {
			// An ownerless score would be invisible to its tenant and, under
			// the legacy rules, readable by whoever can claim the trace id.
			// Skip it rather than fail the rest of the batch.
			logger.WithFields("trace_id", score.TraceID, "name", score.Name).Warn("dropping score without a tenant")
			continue
		}

		now := time.Now()
		if score.Timestamp.IsZero() {
			score.Timestamp = now
		}
		if score.CreatedAt.IsZero() {
			score.CreatedAt = now
		}
		if score.UpdatedAt.IsZero() {
			score.UpdatedAt = now
		}

		var metadataJSON string
		if len(score.Metadata) > 0 {
			if data, err := json.Marshal(score.Metadata); err == nil {
				metadataJSON = string(data)
			}
		}

		_, err = stmt.ExecContext(ctx,
			score.ID,
			score.TraceID,
			score.ObservationID,
			score.Timestamp,
			score.CreatedAt,
			score.UpdatedAt,
			score.Name,
			string(score.Source),
			string(score.DataType),
			score.NumericValue,
			score.StringValue,
			boolToUint8(score.BooleanValue),
			score.Comment,
			score.AuthorUserID,
			score.ConfigID,
			score.QueueID,
			metadataJSON,
			score.Environment,
			score.TenantID,
		)

		if err != nil {
			return fmt.Errorf("failed to insert score %s: %w", score.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	logger.WithFields("count", len(scores)).Debug("batch scores recorded successfully")
	return nil
}

// GetScoresByTrace retrieves the scores the caller's tenant may see for a
// trace: those it owns, plus rows written before scores carried an owner,
// but only when the trace's own spans belong to the tenant. A trace id alone
// is not proof of ownership. Without a tenant in context it returns nothing.
func (r *Recorder) GetScoresByTrace(ctx context.Context, traceID string) ([]*Score, error) {
	byTrace, err := r.GetScoresByTraces(ctx, []string{traceID})
	if err != nil {
		return nil, err
	}
	return byTrace[traceID], nil
}

// spanTenantClause matches a span to a tenant the way trace reads do
// (internal/query/handlers/traces/tenant_filter.go): span attribute first,
// resource attribute only for spans without one.
const spanTenantClause = "(SpanAttributes['tenant.id'] = ? OR (SpanAttributes['tenant.id'] = '' AND ResourceAttributes['tenant.id'] = ?))"

// scoreVisibility returns the WHERE fragment and args that limit a read of
// the given traces' scores to what tenantID may see:
//
//   - rows it owns (TenantId), which is every row written since the column
//     existed;
//   - legacy autoscorer rows, which named their tenant in Environment and
//     carry no score config;
//   - any other legacy row only when the trace belongs to this tenant alone.
//     Trace ids come from the client (OTLP keeps the caller's TraceId), so
//     "one of my spans has this trace id" proves nothing: another tenant can
//     post a span with a trace id it learned. Requiring that no span of the
//     trace belongs to anyone else means such a span can at most hide the
//     victim's legacy scores, never reveal or delete them.
//
// Legacy sampling-runner rows (a score config plus the customer's deployment
// environment in Environment) only pass the third rule.
func scoreVisibility(tenantID, inList string, ids []interface{}) (string, []interface{}) {
	clause := fmt.Sprintf(`(TenantId = ?
		OR (TenantId = '' AND ConfigId = '' AND Environment != '' AND Environment = ?)
		OR (TenantId = '' AND NOT (ConfigId = '' AND Environment != '')
			AND TraceId IN (SELECT TraceId FROM otel_traces WHERE TraceId IN (%s) AND %s)
			AND TraceId NOT IN (SELECT TraceId FROM otel_traces WHERE TraceId IN (%s) AND NOT %s)))`,
		inList, spanTenantClause, inList, spanTenantClause)
	args := []interface{}{tenantID, tenantID}
	args = append(args, ids...)
	args = append(args, tenantID, tenantID)
	args = append(args, ids...)
	args = append(args, tenantID, tenantID)
	return clause, args
}

func (r *Recorder) GetScoresByTraces(ctx context.Context, traceIDs []string) (map[string][]*Score, error) {
	out := map[string][]*Score{}
	tenantID := pkgdb.TenantSchemaFromContext(ctx)
	if len(traceIDs) == 0 || tenantID == "" {
		return out, nil
	}
	placeholders := make([]string, len(traceIDs))
	ids := make([]interface{}, len(traceIDs))
	for i, id := range traceIDs {
		placeholders[i] = "?"
		ids[i] = id
	}
	inList := strings.Join(placeholders, ", ")
	visible, visibleArgs := scoreVisibility(tenantID, inList, ids)
	args := append(append([]interface{}{}, ids...), visibleArgs...)
	query := fmt.Sprintf(`
		SELECT
			ScoreId, TraceId, ObservationId, Timestamp, CreatedAt, UpdatedAt,
			Name, Source, DataType,
			NumericValue, StringValue, BooleanValue,
			Comment, AuthorUserId, ConfigId, QueueId, Metadata, Environment
		FROM otel_trace_scores
		WHERE TraceId IN (%s) AND %s
		ORDER BY Timestamp DESC
	`, inList, visible)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query scores by traces: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		score, err := scanScore(rows)
		if err != nil {
			logger.WithFields("error", err.Error()).Warn("failed to scan score")
			continue
		}
		out[score.TraceID] = append(out[score.TraceID], score)
	}
	return out, rows.Err()
}

// ErrNoTenant is returned when a score would be written without an owner.
var ErrNoTenant = errors.New("score has no tenant")

// ErrScoreNotFound is returned when a score does not exist or belongs to
// another tenant; the two are deliberately indistinguishable.
var ErrScoreNotFound = errors.New("score not found")

// Delete removes a score by ID and TraceID, only when the caller's tenant may
// see it (the GetScoresByTraces rule). Score and trace ids are not secrets:
// without this check any tenant could delete another tenant's scores.
func (r *Recorder) Delete(ctx context.Context, scoreID, traceID string) error {
	if scoreID == "" {
		return fmt.Errorf("score_id is required")
	}
	if traceID == "" {
		return fmt.Errorf("trace_id is required")
	}
	visible, err := r.GetScoresByTraces(ctx, []string{traceID})
	if err != nil {
		return err
	}
	owned := false
	for _, sc := range visible[traceID] {
		if sc.ID == scoreID {
			owned = true
			break
		}
	}
	if !owned {
		return ErrScoreNotFound
	}

	query := `ALTER TABLE otel_trace_scores DELETE WHERE ScoreId = ? AND TraceId = ?`

	_, err = r.db.ExecContext(ctx, query, scoreID, traceID)
	if err != nil {
		logger.WithFields(
			"score_id", scoreID,
			"trace_id", traceID,
			"error", err.Error(),
		).Error("failed to delete score")
		return fmt.Errorf("failed to delete score: %w", err)
	}

	logger.WithFields(
		"score_id", scoreID,
		"trace_id", traceID,
	).Debug("score deleted successfully")

	return nil
}

// scanScore scans a database row into a Score struct
func scanScore(scanner interface {
	Scan(dest ...interface{}) error
}) (*Score, error) {
	var score Score
	var numericValue sql.NullFloat64
	var stringValue sql.NullString
	var booleanValueUint8 sql.NullByte
	var metadataJSON string

	err := scanner.Scan(
		&score.ID,
		&score.TraceID,
		&score.ObservationID,
		&score.Timestamp,
		&score.CreatedAt,
		&score.UpdatedAt,
		&score.Name,
		&score.Source,
		&score.DataType,
		&numericValue,
		&stringValue,
		&booleanValueUint8,
		&score.Comment,
		&score.AuthorUserID,
		&score.ConfigID,
		&score.QueueID,
		&metadataJSON,
		&score.Environment,
	)

	if err != nil {
		return nil, err
	}

	// Convert nullable types
	if numericValue.Valid {
		score.NumericValue = &numericValue.Float64
	}
	if stringValue.Valid {
		score.StringValue = &stringValue.String
	}
	if booleanValueUint8.Valid {
		boolVal := booleanValueUint8.Byte != 0
		score.BooleanValue = &boolVal
	}

	// Parse metadata JSON
	if metadataJSON != "" {
		if err := json.Unmarshal([]byte(metadataJSON), &score.Metadata); err != nil {
			logger.WithFields("score_id", score.ID, "error", err.Error()).Warn("failed to parse metadata")
		}
	}

	return &score, nil
}

// boolToUint8 converts a bool pointer to uint8 pointer (0 or 1)
func boolToUint8(b *bool) *uint8 {
	if b == nil {
		return nil
	}
	var val uint8
	if *b {
		val = 1
	}
	return &val
}
