package invoker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	usagecmd "github.com/everstacklabs/everstack/internal/commands/handlers/usage"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/functions/executor"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/everstacklabs/everstack/internal/usage"
)

func (i *Invoker) recordFunctionExecutionAndUsage(
	ctx context.Context,
	req Request,
	fn *functionsquery.FunctionReadModel,
	executionID string,
	requestID string,
	args map[string]interface{},
	result *executor.ToolResult,
	errorType string,
	errorMessage string,
	startedAt time.Time,
) bool {
	if i.db == nil || fn == nil {
		return false
	}
	recordingCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	completedAt := time.Now().UTC()
	durationMs := completedAt.Sub(startedAt).Milliseconds()
	success := errorMessage == ""
	outputPreview := ""
	if result != nil {
		if result.DurationMs >= 0 && !result.NotStarted {
			durationMs = result.DurationMs
		}
		success = success && result.Success
		if !success && errorMessage == "" {
			errorMessage = result.Error
		}
		if !success && errorType == "" {
			errorType = "execution_error"
		}
		outputPreview = truncatePreview(executor.FormatToolResult(result), 4000)
	}
	storedErrorMessage := truncateRunes(storedText(errorMessage), 2000)
	errorType = storedID(errorType)
	requestID = storedID(requestID)
	toolCallID := storedID(req.ToolCallID)

	const execInsert = `
		INSERT INTO function_executions (
			id, function_id, request_id, tenant_id, mode, source, tool_call_id,
			started_at, completed_at, duration_ms, success,
			error_type, error_message, input_preview, output_preview
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, $9, $10, $11,
			$12, $13, $14, $15
		)
	`
	tx, err := i.db.BeginTxx(recordingCtx, nil)
	if err != nil {
		logger.WithFields("execution_id", executionID, "error", err.Error()).Warn("function invoker: begin recording")
		return false
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(recordingCtx, execInsert,
		executionID, fn.ID, requestID, req.TenantID, fn.Mode, string(req.Source), nullableString(toolCallID),
		startedAt, completedAt, durationMs, success,
		nullableString(errorType), nullableString(storedErrorMessage), truncateJSONPreview(args, 2000), outputPreview,
	); err != nil {
		logger.WithFields(
			"function_id", fn.ID,
			"execution_id", executionID,
			"error", err.Error(),
		).Warn("function invoker: failed to persist execution record")
		return false
	}

	commit := func() bool {
		if err := tx.Commit(); err != nil {
			logger.WithFields("execution_id", executionID, "error", err.Error()).Warn("function invoker: commit recording")
			return false
		}
		return true
	}
	// Validation, capacity and local configuration refusals still belong
	// in history. No invocation took place.
	if result == nil || result.NotStarted {
		return commit()
	}

	// Caller-provided IDs may repeat between tenants or genuine executions.
	// A replay of a committed command must retain the same execution ID.
	sourceRef := executionID
	metadata := map[string]interface{}{
		"execution_id":   executionID,
		"request_id":     requestID,
		"tool_call_id":   toolCallID,
		"function_name":  fn.Name,
		"mode":           fn.Mode,
		"source":         string(req.Source),
		"success":        success,
		"duration_ms":    durationMs,
		"error_type":     errorType,
		"error_message":  storedErrorMessage,
		"correlation_id": storedID(req.CorrelationID),
	}
	periodStart := startedAt
	periodEnd := completedAt
	invocationUsage := usage.BillingUsageRecord{
		IdempotencyKey: "function-invocation:" + sourceRef,
		TenantID:       req.TenantID,
		ResourceType:   "function",
		ResourceID:     fn.ID,
		SourceType:     "function.execution",
		SourceRef:      sourceRef,
		MetricType:     "function.invocations",
		Quantity:       1,
		Unit:           "count",
		Metadata:       metadata,
		PeriodStart:    &periodStart,
		PeriodEnd:      &periodEnd,
	}
	durationUsage := usage.BillingUsageRecord{
		IdempotencyKey: "function-duration:" + sourceRef,
		TenantID:       req.TenantID,
		ResourceType:   "function",
		ResourceID:     fn.ID,
		SourceType:     "function.execution",
		SourceRef:      sourceRef,
		MetricType:     "function.duration_ms",
		Quantity:       float64(durationMs),
		Unit:           "ms",
		Metadata:       metadata,
		PeriodStart:    &periodStart,
		PeriodEnd:      &periodEnd,
	}

	// Keep the execution evidence if the optional metrics cannot be
	// projected. Never commit or publish just one half of the pair.
	if _, err := tx.ExecContext(recordingCtx, "SAVEPOINT function_usage"); err != nil {
		logger.WithFields("execution_id", executionID, "error", err.Error()).Warn("function invoker: create usage savepoint")
		return false
	}
	for _, record := range []usage.BillingUsageRecord{invocationUsage, durationUsage} {
		if err := usage.InsertNewRecordTx(recordingCtx, tx, record); err != nil {
			logger.WithFields(
				"function_id", fn.ID,
				"execution_id", executionID,
				"metric_type", record.MetricType,
				"error", err.Error(),
			).Warn("function invoker: failed to persist usage pair")
			if _, err := tx.ExecContext(recordingCtx, "ROLLBACK TO SAVEPOINT function_usage"); err != nil {
				logger.WithFields("execution_id", executionID, "error", err.Error()).Warn("function invoker: rollback usage pair")
				return false
			}
			return commit()
		}
	}
	if !commit() {
		return false
	}
	i.emitBillingUsageCommand(recordingCtx, req, invocationUsage)
	i.emitBillingUsageCommand(recordingCtx, req, durationUsage)
	return true
}

func (i *Invoker) emitBillingUsageCommand(ctx context.Context, req Request, record usage.BillingUsageRecord) {
	system, err := cqrs.GetSystemFromContext(ctx)
	if err != nil || system == nil || system.CommandBus == nil {
		return
	}
	cmd := usagecmd.NewRecordBillingUsageCommand(record, req.UserID, req.TraceID)
	if err := system.CommandBus.Dispatch(ctx, cmd); err != nil {
		logger.WithFields(
			"idempotency_key", record.IdempotencyKey,
			"source_type", record.SourceType,
			"source_ref", record.SourceRef,
			"error", err.Error(),
		).Warn("function invoker: failed to dispatch billing usage command")
	}
}

func truncateJSONPreview(value interface{}, max int) string {
	data, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return truncatePreview(string(data), max)
}

func truncatePreview(value string, max int) string {
	value = storedText(value)
	if max <= 0 || len(value) <= max {
		return value
	}
	for max > 0 && !utf8.RuneStart(value[max]) {
		max--
	}
	return value[:max]
}

// PostgreSQL text and JSONB reject NUL and invalid UTF-8. A response may
// also contain binary data. Preview failures must not discard accounting.
func storedText(value string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(value, "�"), "\x00", "�")
}

func storedID(value string) string {
	value = storedText(value)
	if utf8.RuneCountInString(value) > 255 {
		return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(value)))
	}
	return value
}

func truncateRunes(value string, max int) string {
	if max <= 0 || utf8.RuneCountInString(value) <= max {
		return value
	}
	const marker = " [truncated]"
	markerRunes := []rune(marker)
	if max <= len(markerRunes) {
		return string(markerRunes[:max])
	}
	runes := []rune(value)
	return string(runes[:max-len(markerRunes)]) + marker
}

func nullableString(value string) interface{} {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}
