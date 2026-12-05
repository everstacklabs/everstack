package v1

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"connectrpc.com/connect"
	functionscmd "github.com/everstacklabs/everstack/internal/commands/handlers/functions"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/utils"
	"github.com/everstacklabs/everstack/internal/query"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	functionspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/structpb"
)

func (s *Server) GetIsolationStatus(ctx context.Context, req *connect.Request[functionspb.GetIsolationStatusRequest]) (*connect.Response[functionspb.GetIsolationStatusResponse], error) {
	available, backend, target := s.isolationStatus()
	message := "Code functions are not available: no sandbox backend is configured."
	if available {
		if backend == "sandbox" && target != "" {
			message = "Functions run on the sandbox backend (" + target + ")."
		} else {
			message = "Functions run on the " + backend + " backend."
		}
	}

	return connect.NewResponse(&functionspb.GetIsolationStatusResponse{
		Available: available,
		Message:   message,
	}), nil
}

func (s *Server) CreateFunction(ctx context.Context, req *connect.Request[functionspb.CreateFunctionRequest]) (*connect.Response[functionspb.CreateFunctionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	// Extract tenant ID from context (set by auth middleware) or fall back to request
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	// Extract user ID from context
	userID := contextkeys.GetUserID(ctx)

	// Convert proto to domain types
	var webhookCfg *functionscmd.WebhookConfig
	if req.Msg.GetWebhook() != nil {
		webhookCfg = &functionscmd.WebhookConfig{
			URL:       req.Msg.GetWebhook().GetUrl(),
			Method:    req.Msg.GetWebhook().GetMethod(),
			Headers:   req.Msg.GetWebhook().GetHeaders(),
			TimeoutMs: req.Msg.GetWebhook().GetTimeoutMs(),
		}
	}

	var proxyCfg *functionscmd.ProxyConfig
	if req.Msg.GetProxy() != nil {
		proxyCfg = &functionscmd.ProxyConfig{
			BaseURL:         req.Msg.GetProxy().GetBaseUrl(),
			Path:            req.Msg.GetProxy().GetPath(),
			Method:          req.Msg.GetProxy().GetMethod(),
			QueryMapping:    req.Msg.GetProxy().GetQueryMapping(),
			HeaderMapping:   req.Msg.GetProxy().GetHeaderMapping(),
			BodyMapping:     req.Msg.GetProxy().GetBodyMapping(),
			ResponseMapping: req.Msg.GetProxy().GetResponseMapping(),
		}
	}

	var isolatedCfg *functionscmd.IsolatedConfig
	if req.Msg.GetIsolated() != nil {
		logIgnoredDockerHost(req.Msg.GetIsolated(), "create")
		networkMode, validationErr := validateIsolatedNetwork(req.Msg.GetIsolated())
		if validationErr != nil {
			return nil, validationErr
		}
		allowedHosts := append([]string(nil), req.Msg.GetIsolated().GetAllowedHosts()...)
		isolatedCfg = &functionscmd.IsolatedConfig{
			Runtime:      req.Msg.GetIsolated().GetRuntime(),
			Code:         req.Msg.GetIsolated().GetCode(),
			Packages:     req.Msg.GetIsolated().GetPackages(),
			NetworkMode:  &networkMode,
			AllowedHosts: &allowedHosts,
		}
	}

	// Convert parameters from Struct to map
	var params map[string]interface{}
	if req.Msg.GetParameters() != nil {
		params = req.Msg.GetParameters().AsMap()
	}

	// Map execution mode
	mode := executionModeToString(req.Msg.GetMode())

	// Guard isolated function creation when no execution backend is available.
	if mode == "isolated" {
		isolationAvailable, _, _ := s.isolationStatus()
		if !isolationAvailable {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Code functions are not available: no sandbox backend is configured."))
		}
	}

	cmd := functionscmd.NewCreateFunctionCommand(
		tenantID,
		req.Msg.GetName(),
		req.Msg.GetDescription(),
		mode,
		params,
		webhookCfg,
		proxyCfg,
		isolatedCfg,
		req.Msg.GetTimeoutMs(),
		req.Msg.GetMemoryMb(),
		req.Msg.GetMaxRetries(),
		userID,
		"", // traceID
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	function := createResponseFallback(cmd.ID, tenantID, req.Msg)
	if stored := readFunction(ctx, sys, cmd.ID, tenantID); stored != nil {
		function = readModelToProto(stored)
	}
	resp := &functionspb.CreateFunctionResponse{Function: function}

	return connect.NewResponse(resp), nil
}

func (s *Server) GetFunction(ctx context.Context, req *connect.Request[functionspb.GetFunctionRequest]) (*connect.Response[functionspb.GetFunctionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	// Extract tenant ID from context or fall back to request
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	if _, err := uuid.Parse(req.Msg.GetId()); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}

	q := functionsquery.NewGetFunctionByIDQuery(req.Msg.GetId(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}

	// Handle wrapped query.Response
	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}

	rm, ok := data.(*functionsquery.FunctionReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	fn := readModelToProto(rm)
	return connect.NewResponse(&functionspb.GetFunctionResponse{Function: fn}), nil
}

func (s *Server) GetFunctionByName(ctx context.Context, req *connect.Request[functionspb.GetFunctionByNameRequest]) (*connect.Response[functionspb.GetFunctionByNameResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	// Extract tenant ID from context or fall back to request
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}

	q := functionsquery.NewGetFunctionByNameQuery(req.Msg.GetName(), tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if res == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}

	// Handle wrapped query.Response
	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}

	rm, ok := data.(*functionsquery.FunctionReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("unexpected data type"))
	}

	fn := readModelToProto(rm)
	return connect.NewResponse(&functionspb.GetFunctionByNameResponse{Function: fn}), nil
}

func (s *Server) ListFunctions(ctx context.Context, req *connect.Request[functionspb.ListFunctionsRequest]) (*connect.Response[functionspb.ListFunctionsResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	// Extract tenant ID from context or fall back to request
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}

	// Convert optional filters
	var mode *string
	if req.Msg.GetMode() != functionspb.ExecutionMode_EXECUTION_MODE_UNSPECIFIED {
		m := executionModeToString(req.Msg.GetMode())
		mode = &m
	}

	var enabled *bool
	if req.Msg.Enabled != nil {
		enabled = req.Msg.Enabled
	}

	q := functionsquery.NewListFunctionsQuery(
		tenantID,
		mode,
		enabled,
		int(req.Msg.GetLimit()),
		int(req.Msg.GetOffset()),
	)

	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var functions []*functionspb.Function
	if res != nil {
		// Handle both direct result and wrapped query.Response
		var data interface{} = res

		// Check if wrapped in query.Response
		if resp, ok := res.(*query.Response); ok {
			data = resp.Data
		}

		if list, ok := data.([]functionsquery.FunctionReadModel); ok {
			for i := range list {
				functions = append(functions, readModelToProto(&list[i]))
			}
		}
	}

	return connect.NewResponse(&functionspb.ListFunctionsResponse{Functions: functions}), nil
}

// requireOwnedFunction returns NotFound unless a function with this id exists
// for the tenant.
func requireOwnedFunction(ctx context.Context, sys *cqrs.System, id, tenantID string) (*functionsquery.FunctionReadModel, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}
	res, err := sys.QueryBus.Execute(ctx, functionsquery.NewGetFunctionByIDQuery(id, tenantID))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}
	if rm, ok := data.(*functionsquery.FunctionReadModel); !ok || rm == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	} else {
		return rm, nil
	}
}

func (s *Server) UpdateFunction(ctx context.Context, req *connect.Request[functionspb.UpdateFunctionRequest]) (*connect.Response[functionspb.UpdateFunctionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	// Extract tenant ID and user ID from context
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	if _, err := uuid.Parse(req.Msg.GetId()); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}
	userID := contextkeys.GetUserID(ctx)

	// The function must belong to the caller. Anything else reads as not found.
	current, err := requireOwnedFunction(ctx, sys, req.Msg.GetId(), tenantID)
	if err != nil {
		return nil, err
	}

	cmd := functionscmd.NewUpdateFunctionCommand(
		req.Msg.GetId(),
		tenantID,
		userID,
		"", // traceID
	)

	// Set optional fields
	if req.Msg.Name != nil {
		cmd.Name = req.Msg.Name
	}
	if req.Msg.Description != nil {
		cmd.Description = req.Msg.Description
	}
	if req.Msg.GetMode() != functionspb.ExecutionMode_EXECUTION_MODE_UNSPECIFIED {
		m := executionModeToString(req.Msg.GetMode())
		cmd.Mode = &m
	}
	if req.Msg.GetParameters() != nil {
		cmd.Parameters = req.Msg.GetParameters().AsMap()
	}
	if req.Msg.GetWebhook() != nil {
		cmd.Webhook = &functionscmd.WebhookConfig{
			URL:       req.Msg.GetWebhook().GetUrl(),
			Method:    req.Msg.GetWebhook().GetMethod(),
			Headers:   req.Msg.GetWebhook().GetHeaders(),
			TimeoutMs: req.Msg.GetWebhook().GetTimeoutMs(),
		}
	}
	if req.Msg.GetProxy() != nil {
		cmd.Proxy = &functionscmd.ProxyConfig{
			BaseURL:         req.Msg.GetProxy().GetBaseUrl(),
			Path:            req.Msg.GetProxy().GetPath(),
			Method:          req.Msg.GetProxy().GetMethod(),
			QueryMapping:    req.Msg.GetProxy().GetQueryMapping(),
			HeaderMapping:   req.Msg.GetProxy().GetHeaderMapping(),
			BodyMapping:     req.Msg.GetProxy().GetBodyMapping(),
			ResponseMapping: req.Msg.GetProxy().GetResponseMapping(),
		}
	}
	if req.Msg.GetIsolated() != nil {
		logIgnoredDockerHost(req.Msg.GetIsolated(), "update")
		networkMode, allowedHosts, validationErr := validateIsolatedNetworkUpdate(req.Msg.GetIsolated())
		if validationErr != nil {
			return nil, validationErr
		}
		cmd.Isolated = &functionscmd.IsolatedConfig{
			Runtime:      req.Msg.GetIsolated().GetRuntime(),
			Code:         req.Msg.GetIsolated().GetCode(),
			Packages:     req.Msg.GetIsolated().GetPackages(),
			NetworkMode:  networkMode,
			AllowedHosts: allowedHosts,
		}
	}

	// Guard switching to isolated mode when no execution backend is available.
	if cmd.Mode != nil && *cmd.Mode == "isolated" {
		isolationAvailable, _, _ := s.isolationStatus()
		if !isolationAvailable {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("Code functions are not available: no sandbox backend is configured."))
		}
	}

	if req.Msg.TimeoutMs != nil {
		cmd.TimeoutMs = req.Msg.TimeoutMs
	}
	if req.Msg.MemoryMb != nil {
		cmd.MemoryMB = req.Msg.MemoryMb
	}
	if req.Msg.MaxRetries != nil {
		cmd.MaxRetries = req.Msg.MaxRetries
	}
	if req.Msg.Enabled != nil {
		cmd.Enabled = req.Msg.Enabled
	}

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	disabled := req.Msg.Enabled != nil && !req.Msg.GetEnabled()
	if disabled {
		if retiree, ok := s.invoker.(interface{ RetireDisabledFunctionEnvironments(string, string) }); ok {
			retiree.RetireDisabledFunctionEnvironments(tenantID, req.Msg.GetId())
		} else if retiree, ok := s.invoker.(interface{ RetireFunctionEnvironments(string, string) }); ok {
			retiree.RetireFunctionEnvironments(tenantID, req.Msg.GetId())
		}
	} else if updateRequiresEnvironmentRetirement(current, req.Msg) {
		if retiree, ok := s.invoker.(interface{ RetireFunctionEnvironments(string, string) }); ok {
			retiree.RetireFunctionEnvironments(tenantID, req.Msg.GetId())
		}
	}

	function := updateResponseFallback(readModelToProto(current), req.Msg)
	if stored := readFunction(ctx, sys, req.Msg.GetId(), tenantID); stored != nil && updateIsVisible(stored, req.Msg) {
		function = readModelToProto(stored)
	}
	return connect.NewResponse(&functionspb.UpdateFunctionResponse{Function: function}), nil
}

func (s *Server) DeleteFunction(ctx context.Context, req *connect.Request[functionspb.DeleteFunctionRequest]) (*connect.Response[functionspb.DeleteFunctionResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}

	// Extract tenant ID and user ID from context
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	if _, err := uuid.Parse(req.Msg.GetId()); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}
	userID := contextkeys.GetUserID(ctx)

	cmd := functionscmd.NewDeleteFunctionCommand(
		req.Msg.GetId(),
		tenantID,
		userID,
		"", // traceID
	)

	if err := sys.CommandBus.Dispatch(ctx, cmd); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if retiree, ok := s.invoker.(interface{ RetireDisabledFunctionEnvironments(string, string) }); ok {
		retiree.RetireDisabledFunctionEnvironments(tenantID, req.Msg.GetId())
	} else if retiree, ok := s.invoker.(interface{ RetireFunctionEnvironments(string, string) }); ok {
		retiree.RetireFunctionEnvironments(tenantID, req.Msg.GetId())
	}

	return connect.NewResponse(&functionspb.DeleteFunctionResponse{
		Success: true,
		Message: "function deletion dispatched",
	}), nil
}

type isolationAvailability interface {
	HasIsolationBackend() bool
	IsolationBackendName() (string, string)
}

func (s *Server) isolationStatus() (available bool, backend, target string) {
	if s == nil || s.ctx == nil {
		return false, "", ""
	}
	value := s.ctx.Value(contextkeys.IsolationAvailable)
	switch state := value.(type) {
	case isolationAvailability:
		if !state.HasIsolationBackend() {
			return false, "", ""
		}
		backend, target = state.IsolationBackendName()
		return true, backend, target
	case bool:
		if state {
			return true, "docker", ""
		}
	}
	return false, "", ""
}

// Helper functions

func executionModeToString(mode functionspb.ExecutionMode) string {
	switch mode {
	case functionspb.ExecutionMode_EXECUTION_MODE_WEBHOOK:
		return "webhook"
	case functionspb.ExecutionMode_EXECUTION_MODE_PROXY:
		return "proxy"
	case functionspb.ExecutionMode_EXECUTION_MODE_ISOLATED:
		return "isolated"
	default:
		return ""
	}
}

func stringToExecutionMode(mode string) functionspb.ExecutionMode {
	switch mode {
	case "webhook":
		return functionspb.ExecutionMode_EXECUTION_MODE_WEBHOOK
	case "proxy":
		return functionspb.ExecutionMode_EXECUTION_MODE_PROXY
	case "isolated":
		return functionspb.ExecutionMode_EXECUTION_MODE_ISOLATED
	default:
		return functionspb.ExecutionMode_EXECUTION_MODE_UNSPECIFIED
	}
}

func readModelToProto(rm *functionsquery.FunctionReadModel) *functionspb.Function {
	fn := &functionspb.Function{
		Id:         rm.ID,
		TenantId:   rm.TenantID,
		Name:       rm.Name,
		Mode:       stringToExecutionMode(rm.Mode),
		TimeoutMs:  rm.TimeoutMs,
		MemoryMb:   rm.MemoryMB,
		MaxRetries: rm.MaxRetries,
		Enabled:    rm.Enabled,
		CreatedAt:  utils.ParseTimestamp(rm.CreatedAt),
		UpdatedAt:  utils.ParseTimestamp(rm.UpdatedAt),
	}

	// Handle nullable description
	if rm.Description.Valid {
		fn.Description = rm.Description.String
	}

	// Parse parameters JSONB
	if len(rm.Parameters) > 0 {
		var params map[string]interface{}
		if err := json.Unmarshal(rm.Parameters, &params); err == nil {
			if s, err := structpb.NewStruct(params); err == nil {
				fn.Parameters = s
			}
		}
	}

	// Build webhook config if present
	if rm.WebhookURL.Valid && rm.WebhookURL.String != "" {
		fn.Webhook = &functionspb.WebhookConfig{
			Url:    rm.WebhookURL.String,
			Method: rm.WebhookMethod.String,
		}
		if rm.WebhookTimeoutMs.Valid {
			fn.Webhook.TimeoutMs = rm.WebhookTimeoutMs.Int32
		}
		if len(rm.WebhookHeaders) > 0 {
			var headers map[string]string
			if err := json.Unmarshal(rm.WebhookHeaders, &headers); err == nil {
				fn.Webhook.Headers = headers
			}
		}
	}

	// Build proxy config if present
	if rm.ProxyBaseURL.Valid && rm.ProxyBaseURL.String != "" {
		fn.Proxy = &functionspb.ProxyConfig{
			BaseUrl: rm.ProxyBaseURL.String,
			Path:    rm.ProxyPath.String,
			Method:  rm.ProxyMethod.String,
		}
		if len(rm.ProxyQueryMapping) > 0 {
			var m map[string]string
			if err := json.Unmarshal(rm.ProxyQueryMapping, &m); err == nil {
				fn.Proxy.QueryMapping = m
			}
		}
		if len(rm.ProxyHeaderMapping) > 0 {
			var m map[string]string
			if err := json.Unmarshal(rm.ProxyHeaderMapping, &m); err == nil {
				fn.Proxy.HeaderMapping = m
			}
		}
		if len(rm.ProxyBodyMapping) > 0 {
			var m map[string]string
			if err := json.Unmarshal(rm.ProxyBodyMapping, &m); err == nil {
				fn.Proxy.BodyMapping = m
			}
		}
		if len(rm.ProxyResponseMapping) > 0 {
			var m map[string]string
			if err := json.Unmarshal(rm.ProxyResponseMapping, &m); err == nil {
				fn.Proxy.ResponseMapping = m
			}
		}
	}

	// Build isolated config if present (Phase 2)
	if rm.Runtime.Valid && rm.Runtime.String != "" {
		networkMode := "deny"
		if rm.NetworkMode.Valid && rm.NetworkMode.String != "" {
			networkMode = rm.NetworkMode.String
		}
		fn.Isolated = &functionspb.IsolatedConfig{
			Runtime:      rm.Runtime.String,
			Code:         rm.Code.String,
			Packages:     rm.Packages,
			NetworkMode:  networkMode,
			AllowedHosts: rm.AllowedHosts,
		}
	}

	return fn
}

func logIgnoredDockerHost(config *functionspb.IsolatedConfig, operation string) {
	if config == nil || strings.TrimSpace(config.GetDockerHost()) == "" {
		return
	}
	logger.WithFields("operation", operation).
		Debug("functions: docker_host is deprecated and ignored")
}
