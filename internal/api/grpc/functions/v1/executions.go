package v1

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	functioninvoker "github.com/everstacklabs/everstack/internal/functions/invoker"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/query"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	functionspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s *Server) InvokeFunction(ctx context.Context, req *connect.Request[functionspb.InvokeFunctionRequest]) (*connect.Response[functionspb.InvokeFunctionResponse], error) {
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	if s.invoker == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("function invocation is unavailable"))
	}
	if _, err := uuid.Parse(req.Msg.GetId()); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}
	input := map[string]interface{}{}
	if req.Msg.GetInput() != nil {
		input = req.Msg.GetInput().AsMap()
	}
	result, err := s.invoker.Invoke(ctx, functioninvoker.Request{
		TenantID:      tenantID,
		UserID:        contextkeys.GetUserID(ctx),
		FunctionID:    req.Msg.GetId(),
		Arguments:     input,
		Source:        functioninvoker.SourceAPI,
		RequestID:     correlation.GetCorrelationID(ctx),
		CorrelationID: correlation.GetCorrelationID(ctx),
	})
	if err != nil {
		return nil, mapInvokeError(err)
	}
	if result == nil || result.ToolResult == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("function invocation failed"))
	}

	value := structpb.NewNullValue()
	if result.ToolResult.Success {
		converted, convertErr := protoValue(result.ToolResult.Content)
		if convertErr != nil {
			return nil, connect.NewError(connect.CodeInternal, errors.New("function result could not be encoded"))
		}
		value = converted
	}
	response := &functionspb.InvokeFunctionResponse{
		ExecutionId: result.ExecutionID,
		Success:     result.ToolResult.Success,
		Result:      value,
		ErrorType:   result.ErrorType,
		DurationMs:  result.DurationMs,
	}
	if !response.Success {
		response.Error = truncateRunes(result.ErrorMessage, 8000)
		if response.Error == "" {
			response.Error = truncateRunes(result.ToolResult.Error, 8000)
		}
	}
	return connect.NewResponse(response), nil
}

func (s *Server) ListFunctionExecutions(ctx context.Context, req *connect.Request[functionspb.ListFunctionExecutionsRequest]) (*connect.Response[functionspb.ListFunctionExecutionsResponse], error) {
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	if _, err := uuid.Parse(req.Msg.GetFunctionId()); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}
	qry, err := functionsquery.NewListFunctionExecutionsQuery(tenantID, req.Msg.GetFunctionId(), int(req.Msg.GetPageSize()), req.Msg.GetPageToken())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if _, err := s.requireOwnedFunction(ctx, tenantID, req.Msg.GetFunctionId()); err != nil {
		return nil, err
	}
	system, err := s.querySystem(ctx)
	if err != nil {
		return nil, err
	}
	res, err := system.QueryBus.Execute(ctx, qry)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to list function executions"))
	}
	data := unwrapQueryResponse(res)
	result, ok := data.(*functionsquery.ListFunctionExecutionsResult)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("unexpected query result type %T", data))
	}
	executions := make([]*functionspb.FunctionExecution, 0, len(result.Executions))
	for index := range result.Executions {
		executions = append(executions, functionExecutionToListProto(&result.Executions[index]))
	}
	return connect.NewResponse(&functionspb.ListFunctionExecutionsResponse{
		Executions:    executions,
		NextPageToken: result.NextPageToken,
	}), nil
}

func (s *Server) GetFunctionExecution(ctx context.Context, req *connect.Request[functionspb.GetFunctionExecutionRequest]) (*connect.Response[functionspb.FunctionExecution], error) {
	tenantID := contextkeys.GetTenantID(ctx)
	if tenantID == "" {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	}
	if _, err := uuid.Parse(req.Msg.GetId()); err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function execution not found"))
	}
	system, err := s.querySystem(ctx)
	if err != nil {
		return nil, err
	}
	res, err := system.QueryBus.Execute(ctx, functionsquery.NewGetFunctionExecutionQuery(tenantID, req.Msg.GetId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to get function execution"))
	}
	data := unwrapQueryResponse(res)
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function execution not found"))
	}
	execution, ok := data.(*functionsquery.FunctionExecutionReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("unexpected query result type %T", data))
	}
	return connect.NewResponse(functionExecutionToProto(execution)), nil
}

func (s *Server) requireOwnedFunction(ctx context.Context, tenantID, functionID string) (*functionsquery.FunctionReadModel, error) {
	system, err := s.querySystem(ctx)
	if err != nil {
		return nil, err
	}
	res, err := system.QueryBus.Execute(ctx, functionsquery.NewGetFunctionByIDQuery(functionID, tenantID))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("failed to get function"))
	}
	data := unwrapQueryResponse(res)
	if data == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	}
	fn, ok := data.(*functionsquery.FunctionReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("unexpected query result type %T", data))
	}
	return fn, nil
}

func (s *Server) querySystem(ctx context.Context) (*cqrs.System, error) {
	system, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		system, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil || system == nil || system.QueryBus == nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("CQRS system not available"))
	}
	return system, nil
}

func unwrapQueryResponse(value interface{}) interface{} {
	if response, ok := value.(*query.Response); ok {
		return response.Data
	}
	return value
}

func mapInvokeError(err error) error {
	switch {
	case errors.Is(err, functioninvoker.ErrFunctionNotFound):
		return connect.NewError(connect.CodeNotFound, errors.New("function not found"))
	case errors.Is(err, functioninvoker.ErrFunctionDisabled):
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("function is disabled"))
	case errors.Is(err, functioninvoker.ErrInputTooLarge), errors.Is(err, functioninvoker.ErrInvalidArguments):
		return connect.NewError(connect.CodeInvalidArgument, errors.New("function input is invalid or too large"))
	case errors.Is(err, functioninvoker.ErrTooManyConcurrent):
		return connect.NewError(connect.CodeResourceExhausted, errors.New("function execution capacity is exhausted"))
	case errors.Is(err, functioninvoker.ErrEnvironmentCapacity):
		return connect.NewError(connect.CodeResourceExhausted, errors.New("function environment capacity reached"))
	case errors.Is(err, functioninvoker.ErrNoExecutorAvailable):
		var unavailable *functioninvoker.NoExecutorError
		if errors.As(err, &unavailable) && unavailable.Mode == "isolated" {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("Code functions are unavailable because no sandbox backend is configured."))
		}
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("function execution mode is unavailable"))
	case errors.Is(err, functioninvoker.ErrTenantRequired):
		return connect.NewError(connect.CodePermissionDenied, errors.New("tenant context missing"))
	default:
		return connect.NewError(connect.CodeInternal, errors.New("function invocation failed"))
	}
}

func protoValue(value interface{}) (*structpb.Value, error) {
	converted, err := structpb.NewValue(value)
	if err == nil {
		return converted, nil
	}
	data, marshalErr := json.Marshal(value)
	if marshalErr != nil {
		return nil, marshalErr
	}
	var normalized interface{}
	if unmarshalErr := json.Unmarshal(data, &normalized); unmarshalErr != nil {
		return nil, unmarshalErr
	}
	return structpb.NewValue(normalized)
}

func functionExecutionToListProto(execution *functionsquery.FunctionExecutionReadModel) *functionspb.FunctionExecution {
	message := functionExecutionToProto(execution)
	message.ErrorMessage = truncateRunes(message.ErrorMessage, 500)
	message.InputPreview = truncateRunes(message.InputPreview, 500)
	message.OutputPreview = truncateRunes(message.OutputPreview, 500)
	return message
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if max <= 0 || len(runes) <= max {
		return value
	}
	const marker = " [truncated]"
	markerRunes := []rune(marker)
	if max <= len(markerRunes) {
		return string(markerRunes[:max])
	}
	return string(runes[:max-len(markerRunes)]) + marker
}

func functionExecutionToProto(execution *functionsquery.FunctionExecutionReadModel) *functionspb.FunctionExecution {
	message := &functionspb.FunctionExecution{
		Id:            execution.ID,
		FunctionId:    execution.FunctionID,
		RequestId:     execution.RequestID,
		Mode:          execution.Mode,
		Source:        execution.Source.String,
		StartedAt:     timestamppb.New(execution.StartedAt),
		DurationMs:    execution.DurationMs.Int64,
		Success:       execution.Success,
		ErrorType:     execution.ErrorType.String,
		ErrorMessage:  execution.ErrorMessage.String,
		InputPreview:  execution.InputPreview.String,
		OutputPreview: execution.OutputPreview.String,
	}
	if execution.CompletedAt.Valid {
		message.CompletedAt = timestamppb.New(execution.CompletedAt.Time)
	}
	return message
}
