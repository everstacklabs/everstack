package invoker

import (
	"context"
	"encoding/json"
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
		if result.DurationMs > 0 {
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
	storedErrorMessage := truncateRunes(errorMessage, 2000)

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
	executionInserted := true
	if _, err := i.db.ExecContext(recordingCtx, execInsert,
		executionID, fn.ID, requestID, req.TenantID, fn.Mode, string(req.Source), nullableString(req.ToolCallID),
		startedAt, completedAt, durationMs, success,
		nullableString(errorType), nullableString(storedErrorMessage), truncateJSONPreview(args, 2000), outputPreview,
	); err != nil {
		executionInserted = false
		logger.WithFields(
			"function_id", fn.ID,
			"execution_id", executionID,
			"error", err.Error(),
		).Warn("function invoker: failed to persist execution record")
	}

	sourceRefSuffix := strings.TrimSpace(req.ToolCallID)
	if sourceRefSuffix == "" {
		sourceRefSuffix = executionID
	}
	sourceRef := requestID + ":" + sourceRefSuffix
	metadata := map[string]interface{}{
		"request_id":     requestID,
		"tool_call_id":   req.ToolCallID,
		"function_name":  fn.Name,
		"mode":           fn.Mode,
		"source":         string(req.Source),
		"success":        success,
		"duration_ms":    durationMs,
		"error_type":     errorType,
		"error_message":  storedErrorMessage,
		"correlation_id": req.CorrelationID,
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

	i.emitBillingUsageCommand(recordingCtx, req, invocationUsage)
	i.emitBillingUsageCommand(recordingCtx, req, durationUsage)
	for _, record := range []usage.BillingUsageRecord{invocationUsage, durationUsage} {
		if err := usage.InsertBillingUsageRecord(recordingCtx, i.db, record); err != nil {
			logger.WithFields(
				"function_id", fn.ID,
				"execution_id", executionID,
				"metric_type", record.MetricType,
				"error", err.Error(),
			).Warn("function invoker: failed to persist billing usage record")
		}
	}
	return executionInserted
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
	if max <= 0 || len(value) <= max {
		return value
	}
	return value[:max]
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
