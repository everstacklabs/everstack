package invoker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/everstacklabs/everstack/internal/functions/executor"
	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/functions/isolation/envmanager"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

const (
	MaxInputBytes                 = 1 << 20
	DefaultMaxConcurrentPerTenant = 20
	defaultTimeoutOverhead        = 10 * time.Second
)

type Source string

const (
	SourceTool     Source = "tool"
	SourceAPI      Source = "api"
	SourceWorkflow Source = "workflow"
	SourceAgent    Source = "agent"
)

var (
	ErrFunctionNotFound    = errors.New("function not found")
	ErrFunctionDisabled    = errors.New("function is disabled")
	ErrInputTooLarge       = errors.New("function input is too large")
	ErrTooManyConcurrent   = errors.New("too many concurrent function executions")
	ErrNoExecutorAvailable = errors.New("no executor available for function mode")
	ErrEnvironmentCapacity = errors.New("function environment capacity reached")
	ErrTenantRequired      = errors.New("function invocation requires a tenant")
	ErrInvalidArguments    = errors.New("invalid function arguments")
	ErrInvalidSource       = errors.New("invalid function invocation source")
	ErrFunctionLookup      = errors.New("function lookup failed")
)

type InputTooLargeError struct {
	Size  int
	Limit int
}

func (e *InputTooLargeError) Error() string {
	return fmt.Sprintf("function input is %d bytes; maximum is %d bytes", e.Size, e.Limit)
}

func (e *InputTooLargeError) Unwrap() error { return ErrInputTooLarge }

type ConcurrencyLimitError struct {
	Limit int
}

func (e *ConcurrencyLimitError) Error() string {
	return fmt.Sprintf("too many concurrent function executions; maximum is %d", e.Limit)
}

func (e *ConcurrencyLimitError) Unwrap() error { return ErrTooManyConcurrent }

type NoExecutorError struct {
	Mode executor.ExecutionMode
}

func (e *NoExecutorError) Error() string {
	return fmt.Sprintf("no executor registered for mode: %s", e.Mode)
}

func (e *NoExecutorError) Unwrap() error { return ErrNoExecutorAvailable }

type EnvironmentCapacityError struct {
	cause error
}

func (e *EnvironmentCapacityError) Error() string { return ErrEnvironmentCapacity.Error() }
func (e *EnvironmentCapacityError) Unwrap() error { return e.cause }
func (e *EnvironmentCapacityError) Is(target error) bool {
	return target == ErrEnvironmentCapacity
}

type InvalidArgumentsError struct {
	cause error
}

func (e *InvalidArgumentsError) Error() string { return e.cause.Error() }
func (e *InvalidArgumentsError) Unwrap() error { return e.cause }
func (e *InvalidArgumentsError) Is(target error) bool {
	return target == ErrInvalidArguments
}

type Request struct {
	TenantID        string
	UserID          string
	FunctionID      string
	FunctionName    string
	Arguments       interface{}
	Source          Source
	RequestID       string
	CorrelationID   string
	TraceID         string
	ToolCallID      string
	TimeoutOverride time.Duration
}

type Result struct {
	ExecutionID    string
	Function       *functionsquery.FunctionReadModel
	ToolResult     *executor.ToolResult
	ExecutionError error
	ErrorType      string
	ErrorMessage   string
	DurationMs     int64
}

type Config struct {
	MaxConcurrentPerTenant int
	TimeoutOverhead        time.Duration
	Lookup                 FunctionLookup
}

type Invoker struct {
	db              *sqlx.DB
	registry        *executor.Registry
	lookup          FunctionLookup
	maxConcurrent   int
	timeoutOverhead time.Duration

	mu     sync.Mutex
	active map[string]int
}

func New(db *sqlx.DB, registry *executor.Registry, cfg Config) *Invoker {
	if registry == nil {
		registry = executor.NewRegistry()
	}
	lookup := cfg.Lookup
	if lookup == nil && db != nil {
		lookup = NewDBFunctionLookup(db)
	}
	maxConcurrent := cfg.MaxConcurrentPerTenant
	if maxConcurrent <= 0 {
		maxConcurrent = DefaultMaxConcurrentPerTenant
	}
	timeoutOverhead := cfg.TimeoutOverhead
	if timeoutOverhead <= 0 {
		timeoutOverhead = defaultTimeoutOverhead
	}
	return &Invoker{
		db:              db,
		registry:        registry,
		lookup:          lookup,
		maxConcurrent:   maxConcurrent,
		timeoutOverhead: timeoutOverhead,
		active:          make(map[string]int),
	}
}

func (i *Invoker) RegisterExecutor(exec executor.Executor) {
	if i == nil || exec == nil {
		return
	}
	i.registry.RegisterExecutor(exec)
}

func (i *Invoker) HasExecutor(mode executor.ExecutionMode) bool {
	return i != nil && i.registry.HasExecutor(mode)
}

// RetireFunctionEnvironments prevents stale persistent environments from
// accepting calls after a function is disabled or deleted.
func (i *Invoker) RetireFunctionEnvironments(tenantID, functionID string) {
	if i == nil || i.registry == nil {
		return
	}
	if retiree, ok := i.registry.Executor(executor.ModeIsolated).(interface{ RetireFunction(string, string) }); ok {
		retiree.RetireFunction(tenantID, functionID)
	}
}

// RetireDisabledFunctionEnvironments also blocks fresh environment creation
// while a disable or delete propagates to concurrent requests.
func (i *Invoker) RetireDisabledFunctionEnvironments(tenantID, functionID string) {
	if i == nil || i.registry == nil {
		return
	}
	if retiree, ok := i.registry.Executor(executor.ModeIsolated).(interface{ RetireDisabledFunction(string, string) }); ok {
		retiree.RetireDisabledFunction(tenantID, functionID)
	}
}

func (i *Invoker) Lookup(ctx context.Context, req Request) (*functionsquery.FunctionReadModel, error) {
	if i == nil || i.lookup == nil {
		return nil, ErrFunctionNotFound
	}
	if strings.TrimSpace(req.TenantID) == "" {
		return nil, ErrTenantRequired
	}
	if !validSource(req.Source) {
		return nil, ErrInvalidSource
	}

	var (
		fn  *functionsquery.FunctionReadModel
		err error
	)
	if strings.TrimSpace(req.FunctionID) != "" {
		if _, parseErr := uuid.Parse(req.FunctionID); parseErr != nil {
			return nil, ErrFunctionNotFound
		}
		fn, err = i.lookup.GetFunctionByID(ctx, req.FunctionID, req.TenantID)
	} else if strings.TrimSpace(req.FunctionName) != "" {
		fn, err = i.lookup.GetFunctionByName(ctx, req.FunctionName, req.TenantID)
	} else {
		return nil, ErrFunctionNotFound
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrFunctionNotFound
	}
	if err != nil {
		return nil, err
	}
	if fn == nil {
		return nil, ErrFunctionNotFound
	}
	if req.FunctionName != "" && fn.Name != req.FunctionName {
		return nil, ErrFunctionNotFound
	}
	// The row must be the request tenant's, whatever the lookup returned: a
	// function is only ever run for the tenant that registered it.
	if !SameTenant(fn.TenantID, req.TenantID) {
		return nil, ErrFunctionNotFound
	}
	if !fn.Enabled {
		return nil, ErrFunctionDisabled
	}
	return fn, nil
}

// SameTenant compares tenant ids the way the functions table does: the
// column is a UUID, so a row comes back in canonical form whatever spelling
// the request used. Ids that are not UUIDs compare as strings. Every check
// that a function row is the request tenant's uses it.
func SameTenant(a, b string) bool {
	if a == b {
		return true
	}
	ua, errA := uuid.Parse(strings.TrimSpace(a))
	ub, errB := uuid.Parse(strings.TrimSpace(b))
	return errA == nil && errB == nil && ua == ub
}

func (i *Invoker) ListEnabledFunctionNames(ctx context.Context, tenantID string, source Source) ([]string, error) {
	if i == nil || i.lookup == nil {
		return nil, nil
	}
	if !validSource(source) {
		return nil, ErrInvalidSource
	}
	return i.lookup.ListEnabledFunctionNames(ctx, tenantID)
}

func (i *Invoker) Invoke(ctx context.Context, req Request) (*Result, error) {
	fn, err := i.Lookup(ctx, req)
	if err != nil {
		if errors.Is(err, ErrFunctionNotFound) || errors.Is(err, ErrFunctionDisabled) {
			logRefusedInvocation(req, err)
		}
		if errors.Is(err, ErrFunctionNotFound) || errors.Is(err, ErrFunctionDisabled) || errors.Is(err, ErrTenantRequired) || errors.Is(err, ErrInvalidSource) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrFunctionLookup, err)
	}

	// Lookup already checked the owner. Use its canonical identity in
	// text-based usage records as well as the UUID history and admission.
	req.TenantID = fn.TenantID
	// A refusal by the registry must not become persisted history (even
	// malformed arguments never reaching the registry can contain content).
	if retention.Enabled(contextkeys.WithTenantID(ctx, req.TenantID)) {
		return nil, retention.ErrContentPersistence
	}
	requestID := strings.TrimSpace(req.RequestID)
	if requestID == "" {
		requestID = uuid.NewString()
	}
	executionID := uuid.NewString()
	startedAt := time.Now().UTC()

	args, inputErr := normalizeArguments(req.Arguments)
	if inputErr != nil {
		if errors.Is(inputErr, ErrInputTooLarge) {
			logRefusedInvocation(req, inputErr)
			return nil, inputErr
		}
		i.recordFunctionExecutionAndUsage(ctx, req, fn, executionID, requestID, args, nil, "validation_error", inputErr.Error(), startedAt)
		return nil, inputErr
	}

	if !i.acquire(req.TenantID) {
		limitErr := &ConcurrencyLimitError{Limit: i.maxConcurrent}
		logRefusedInvocation(req, limitErr)
		return nil, limitErr
	}
	defer i.release(req.TenantID)

	config := buildFunctionConfig(fn)
	if req.Source == SourceWorkflow || req.Source == SourceAgent {
		config.MaxRetries = 0
	}
	if !i.registry.HasExecutor(config.Mode) {
		execErr := &NoExecutorError{Mode: config.Mode}
		logRefusedInvocation(req, execErr)
		return nil, execErr
	}

	timeout := time.Duration(config.TimeoutMs)*time.Millisecond + i.timeoutOverhead
	if timeout <= i.timeoutOverhead {
		timeout = 30*time.Second + i.timeoutOverhead
	}
	if req.TimeoutOverride > 0 {
		timeout = req.TimeoutOverride
		config.TimeoutMs = int32(timeout / time.Millisecond)
		config.WebhookTimeoutMs = 0
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	toolCallID := strings.TrimSpace(req.ToolCallID)
	if toolCallID == "" {
		toolCallID = uuid.NewString()
	}
	toolResult, executionErr := safeExecute(i.registry, execCtx, &executor.ExecutionContext{
		RequestID:     requestID,
		TenantID:      req.TenantID,
		UserID:        req.UserID,
		CorrelationID: req.CorrelationID,
		TraceID:       req.TraceID,
		Timeout:       timeout,
	}, config, &executor.ToolCall{ID: toolCallID, Name: fn.Name, Arguments: args})

	if errors.Is(executionErr, retention.ErrContentPersistence) {
		return nil, retention.ErrContentPersistence
	}
	if envmanager.IsCapacityError(executionErr) {
		capacityErr := &EnvironmentCapacityError{cause: executionErr}
		i.recordFunctionExecutionAndUsage(ctx, req, fn, executionID, requestID, args, nil, "capacity_exhausted", capacityErr.Error(), startedAt)
		return nil, capacityErr
	}
	if toolResult == nil {
		message := "function execution failed"
		if executionErr != nil {
			message = executionErr.Error()
		}
		toolResult = &executor.ToolResult{ToolCallID: toolCallID, Success: false, Error: message}
	}
	if toolResult.DurationMs <= 0 {
		toolResult.DurationMs = time.Since(startedAt).Milliseconds()
	}
	if toolResult.Error == "" && executionErr != nil && config.Mode != executor.ModeIsolated {
		toolResult.Error = executionErr.Error()
	}
	toolResult.Error = boundExecutionError(config, args, toolResult.Error)
	resultExecutionErr := executionErr

	errorType := toolResult.ErrorType
	errorMessage := ""
	if !toolResult.Success || executionErr != nil {
		if config.Mode == executor.ModeIsolated {
			var unavailable *envmanager.RuntimeUnavailableError
			if errors.As(executionErr, &unavailable) {
				toolResult.NotStarted = true
			}
			errorType, errorMessage = isolatedPublicError(toolResult, executionErr)
			if executionErr != nil {
				logger.WithFields(
					"function_id", fn.ID,
					"tenant_id", req.TenantID,
					"request_id", requestID,
					"error", executionErr.Error(),
				).Error("function invoker: isolated executor infrastructure failure")
				toolResult.Error = "function execution failed"
				toolResult.ErrorType = "executor_error"
				resultExecutionErr = errors.New("function execution failed")
			}
		} else {
			errorMessage = toolResult.Error
			if errorType == "" {
				if executionErr != nil {
					errorType = "executor_error"
				} else {
					errorType = "execution_error"
				}
			}
		}
	}

	if !i.recordFunctionExecutionAndUsage(ctx, req, fn, executionID, requestID, args, toolResult, errorType, errorMessage, startedAt) {
		executionID = ""
	}
	return &Result{
		ExecutionID:    executionID,
		Function:       fn,
		ToolResult:     toolResult,
		ExecutionError: resultExecutionErr,
		ErrorType:      errorType,
		ErrorMessage:   errorMessage,
		DurationMs:     toolResult.DurationMs,
	}, nil
}

func isolatedPublicError(result *executor.ToolResult, executionErr error) (string, string) {
	var unavailable *envmanager.RuntimeUnavailableError
	if errors.As(executionErr, &unavailable) {
		return string(isolation.ErrorTypeSetup), unavailable.Error()
	}
	if executionErr != nil {
		return "executor_error", "function execution failed"
	}
	switch isolation.ErrorType(result.ErrorType) {
	case isolation.ErrorTypeTimeout:
		return result.ErrorType, "execution timeout exceeded"
	case isolation.ErrorTypeCancelled:
		return result.ErrorType, "execution cancelled before it finished"
	case isolation.ErrorTypeSetup, isolation.ErrorTypePackage:
		return result.ErrorType, result.Error
	case isolation.ErrorTypeRuntime, isolation.ErrorTypeSyntax, isolation.ErrorTypeOOM:
		return result.ErrorType, tenantCodeErrorMessage(result.Error)
	default:
		return "execution_error", "function execution failed"
	}
}

func tenantCodeErrorMessage(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "function execution failed"
	}
	lines := strings.Split(raw, "\n")
	for index := len(lines) - 1; index >= 0; index-- {
		line := strings.TrimSpace(lines[index])
		if line == "" || strings.HasPrefix(line, "at ") || strings.Contains(line, "throw new ") {
			continue
		}
		if strings.Contains(line, "Error:") || strings.Contains(line, "Exception:") {
			return line
		}
	}
	for index := len(lines) - 1; index >= 0; index-- {
		if line := strings.TrimSpace(lines[index]); line != "" && !strings.HasPrefix(line, "at ") {
			return line
		}
	}
	return raw
}

func logRefusedInvocation(req Request, err error) {
	logger.WithFields(
		"tenant_id", req.TenantID,
		"function_id", req.FunctionID,
		"function_name", req.FunctionName,
		"source", req.Source,
		"reason", err.Error(),
	).Debug("function invoker: refused invocation")
}

func boundExecutionError(config *executor.FunctionConfig, args map[string]interface{}, message string) string {
	if message == "" {
		return ""
	}
	for _, value := range configuredHeaderValues(config, args) {
		if value != "" {
			message = strings.ReplaceAll(message, value, "[redacted]")
		}
	}
	return truncateRunes(message, 8000)
}

func configuredHeaderValues(config *executor.FunctionConfig, args map[string]interface{}) []string {
	values := make([]string, 0, len(config.WebhookHeaders)+len(config.ProxyHeaderMapping))
	for _, value := range config.WebhookHeaders {
		values = append(values, value)
	}
	for _, path := range config.ProxyHeaderMapping {
		if strings.HasPrefix(path, "$") {
			values = append(values, strings.TrimPrefix(path, "$"))
			continue
		}
		if value := mappedStringValue(args, path); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func mappedStringValue(args map[string]interface{}, path string) string {
	var current interface{} = args
	for _, part := range strings.Split(path, ".") {
		values, ok := current.(map[string]interface{})
		if !ok {
			return ""
		}
		current = values[part]
	}
	if current == nil {
		return ""
	}
	return fmt.Sprintf("%v", current)
}

func safeExecute(registry *executor.Registry, ctx context.Context, execCtx *executor.ExecutionContext, config *executor.FunctionConfig, call *executor.ToolCall) (result *executor.ToolResult, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("function executor panicked")
			result = &executor.ToolResult{ToolCallID: call.ID, Success: false, Error: "function execution failed", ErrorType: "executor_error"}
		}
	}()
	return registry.Execute(ctx, execCtx, config, call)
}

func normalizeArguments(value interface{}) (map[string]interface{}, error) {
	var raw []byte
	switch typed := value.(type) {
	case nil:
		raw = []byte("{}")
	case string:
		raw = []byte(typed)
	case []byte:
		raw = typed
	case json.RawMessage:
		raw = typed
	default:
		var err error
		raw, err = json.Marshal(value)
		if err != nil {
			return nil, &InvalidArgumentsError{cause: fmt.Errorf("failed to encode function arguments: %w", err)}
		}
	}
	if len(raw) > MaxInputBytes {
		return nil, &InputTooLargeError{Size: len(raw), Limit: MaxInputBytes}
	}
	args, err := executor.ParseToolCallArguments(string(raw))
	if err != nil {
		return nil, &InvalidArgumentsError{cause: err}
	}
	return args, nil
}

func validSource(source Source) bool {
	switch source {
	case SourceTool, SourceAPI, SourceWorkflow, SourceAgent:
		return true
	default:
		return false
	}
}

func (i *Invoker) acquire(tenantID string) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.active[tenantID] >= i.maxConcurrent {
		return false
	}
	i.active[tenantID]++
	return true
}

func (i *Invoker) release(tenantID string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.active[tenantID] <= 1 {
		delete(i.active, tenantID)
		return
	}
	i.active[tenantID]--
}

func buildFunctionConfig(fn *functionsquery.FunctionReadModel) *executor.FunctionConfig {
	config := &executor.FunctionConfig{
		ID:         fn.ID,
		TenantID:   fn.TenantID,
		Name:       fn.Name,
		Mode:       executor.ExecutionMode(fn.Mode),
		TimeoutMs:  fn.TimeoutMs,
		MaxRetries: fn.MaxRetries,
	}
	decodeJSON(fn.Parameters, &config.Parameters)
	if fn.WebhookURL.Valid {
		config.WebhookURL = fn.WebhookURL.String
	}
	if fn.WebhookMethod.Valid {
		config.WebhookMethod = fn.WebhookMethod.String
	}
	if fn.WebhookTimeoutMs.Valid {
		config.WebhookTimeoutMs = fn.WebhookTimeoutMs.Int32
	}
	decodeJSON(fn.WebhookHeaders, &config.WebhookHeaders)
	if fn.ProxyBaseURL.Valid {
		config.ProxyBaseURL = fn.ProxyBaseURL.String
	}
	if fn.ProxyPath.Valid {
		config.ProxyPath = fn.ProxyPath.String
	}
	if fn.ProxyMethod.Valid {
		config.ProxyMethod = fn.ProxyMethod.String
	}
	decodeJSON(fn.ProxyQueryMapping, &config.ProxyQueryMapping)
	decodeJSON(fn.ProxyHeaderMapping, &config.ProxyHeaderMapping)
	decodeJSON(fn.ProxyBodyMapping, &config.ProxyBodyMapping)
	decodeJSON(fn.ProxyResponseMapping, &config.ProxyResponseMapping)
	if fn.Runtime.Valid {
		config.Runtime = fn.Runtime.String
	}
	if fn.Code.Valid {
		config.Code = fn.Code.String
	}
	config.Packages = fn.Packages
	config.NetworkMode = "deny"
	if fn.NetworkMode.Valid {
		config.NetworkMode = fn.NetworkMode.String
	}
	config.AllowedHosts = fn.AllowedHosts
	config.VCPUs = int(fn.VCPUs)
	if config.VCPUs == 0 {
		config.VCPUs = 1
	}
	config.MemoryMB = int(fn.MemoryMB)
	if config.MemoryMB == 0 {
		config.MemoryMB = 512
	}
	return config
}

func decodeJSON(data []byte, out interface{}) {
	if len(data) > 0 {
		_ = json.Unmarshal(data, out)
	}
}
