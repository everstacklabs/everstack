package v1

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	traceshandler "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	tracesconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracespbconnect"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Server implements the TracesService gRPC server
type Server struct {
	ctx context.Context
}

// CreateServerWithContext creates a new traces gRPC server with context
func CreateServerWithContext(ctx context.Context) *Server {
	return &Server{ctx: ctx}
}

// FileDescriptor returns the file descriptor for this service
func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return tracespb.File_everstack_traces_v1_traces_service_proto
}

// AppName returns the service name
func (s *Server) AppName() string {
	return tracesconnect.TracesServiceName
}

// MethodPrefix returns the method prefix
func (s *Server) MethodPrefix() string {
	return tracesconnect.TracesServiceName
}

// ListTraces streams traces from ClickHouse OTEL traces
// Server-streaming: initial backfill + real-time tail
func (s *Server) ListTraces(
	ctx context.Context,
	req *connect.Request[tracespb.ListTracesRequest],
	stream *connect.ServerStream[tracespb.Trace],
) error {
	// Get CQRS system from context
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}

	// Parse time range
	from := time.Now().Add(-24 * time.Hour)
	if req.Msg.GetFrom() != nil {
		from = req.Msg.GetFrom().AsTime()
	}

	to := time.Time{}
	if req.Msg.GetTo() != nil {
		to = req.Msg.GetTo().AsTime()
	}

	// Build query
	limit := int(req.Msg.GetLimit())
	if limit <= 0 || limit > 1000 {
		limit = 100
	}

	sent := make(map[string]bool, 1024) // Track trace_id

	// Send initial batch
	listQuery := traceshandler.NewListTracesQuery(
		req.Msg.GetTenantId(),
		from,
		to,
		req.Msg.GetModel(),
		req.Msg.GetProvider(),
		req.Msg.GetStatusCode(),
		"", // userID
		"", // traceID for tracking
	)
	listQuery.Limit = limit
	listQuery.Offset = int(req.Msg.GetOffset())

	result, err := sys.QueryBus.Execute(ctx, listQuery)
	if err == nil {
		response, ok := result.(*query.Response)
		if !ok {
			logger.WithFields("result_type", result).Error("invalid result type from ListTracesQuery")
		} else if traces, ok := response.Data.([]query.TraceReadModel); !ok {
			logger.WithFields("result_type", response.Data).Error("invalid data type in query response")
		} else {
			logger.WithFields("trace_count", len(traces)).Debug("sending initial traces batch to client")
			for _, trace := range traces {
				if trace.TraceID == "" {
					continue
				}
				pbTrace := toProtoTrace(&trace)
				if err := stream.Send(pbTrace); err != nil {
					logger.WithError(err).Error("failed to send trace to client")
					return err
				}
				sent[trace.TraceID] = true
			}
			logger.WithFields("sent_count", len(sent)).Debug("initial traces batch sent successfully")
		}
	} else {
		// Context canceled is expected when client disconnects
		if ctx.Err() != nil {
			logger.Debug("initial traces fetch canceled by client")
			return nil
		}
		logger.WithError(err).Error("failed to fetch initial traces")
	}

	// Tail loop: poll every 1s for new traces (matching batch timeout)
	// Skip tail loop if 'to' is provided (historical/paused mode)
	if !to.IsZero() {
		logger.Debug("historical mode detected (to parameter provided), skipping tail loop")
		return nil
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			// Keep buffer size manageable
			if len(sent) > 500 {
				// Clear half the oldest entries
				count := 0
				for k := range sent {
					delete(sent, k)
					count++
					if count >= 250 {
						break
					}
				}
			}

			// In tail loop, get latest traces
			lookbackFrom := time.Now().Add(-60 * time.Second)
			tailQuery := traceshandler.NewListTracesQuery(
				req.Msg.GetTenantId(),
				lookbackFrom,
				time.Time{}, // no 'to' for live mode
				req.Msg.GetModel(),
				req.Msg.GetProvider(),
				req.Msg.GetStatusCode(),
				"",
				"",
			)
			tailQuery.Limit = 100

			result, err := sys.QueryBus.Execute(ctx, tailQuery)
			if err != nil {
				continue
			}

			response, ok := result.(*query.Response)
			if !ok {
				continue
			}

			traces, ok := response.Data.([]query.TraceReadModel)
			if !ok {
				continue
			}

			for _, trace := range traces {
				if trace.TraceID == "" {
					continue
				}

				// Skip if already sent
				if sent[trace.TraceID] {
					continue
				}

				pbTrace := toProtoTrace(&trace)
				if err := stream.Send(pbTrace); err != nil {
					return err
				}
				sent[trace.TraceID] = true
			}
		}
	}
}

// GetTraceByID retrieves all spans for a specific trace
func (s *Server) GetTraceByID(
	ctx context.Context,
	req *connect.Request[tracespb.GetTraceByIDRequest],
) (*connect.Response[tracespb.GetTraceByIDResponse], error) {
	// Get CQRS system from context
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	getByIDQuery := traceshandler.NewGetTraceByIDQuery(req.Msg.GetTraceId(), "", "")

	result, err := sys.QueryBus.Execute(ctx, getByIDQuery)
	if err != nil {
		logger.WithError(err).Error("failed to get trace by ID")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	response, ok := result.(*query.Response)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}

	spans, ok := response.Data.([]query.SpanReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	pbSpans := make([]*tracespb.Span, len(spans))
	for i, span := range spans {
		pbSpans[i] = toProtoSpan(&span)
	}

	return connect.NewResponse(&tracespb.GetTraceByIDResponse{
		Spans: pbSpans,
	}), nil
}

// GetTraceTree retrieves a trace in hierarchical tree structure
func (s *Server) GetTraceTree(
	ctx context.Context,
	req *connect.Request[tracespb.GetTraceTreeRequest],
) (*connect.Response[tracespb.GetTraceTreeResponse], error) {
	// Get CQRS system from context
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	treeQuery := traceshandler.NewGetTraceTreeQuery(req.Msg.GetTraceId(), "", "")

	result, err := sys.QueryBus.Execute(ctx, treeQuery)
	if err != nil {
		logger.WithError(err).Error("failed to get trace tree")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	response, ok := result.(*query.Response)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}

	treeNode, ok := response.Data.(*query.SpanTreeNode)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	pbTreeNode := toProtoSpanTreeNode(treeNode)

	return connect.NewResponse(&tracespb.GetTraceTreeResponse{
		Root: pbTreeNode,
	}), nil
}

// Helper functions to convert query models to proto messages

func toProtoTrace(trace *query.TraceReadModel) *tracespb.Trace {
	// Determine status based on error count
	status := "success"
	if trace.ErrorCount > 0 {
		status = "error"
	}

	return &tracespb.Trace{
		TraceId:        trace.TraceID,
		StartTime:      timestamppb.New(trace.StartTime),
		EndTime:        timestamppb.New(trace.EndTime),
		TotalDuration:  trace.TotalDuration,
		ErrorCount:     int32(trace.ErrorCount),
		RequestedModel: trace.RequestedModel,
		ServedModel:    trace.ServedModel,
		LlmModel:       trace.LLMModel,
		TenantId:       trace.TenantID,
		SpanCount:      int32(trace.SpanCount),
		Status:         status,
		// Rich trace fields
		TraceInput:      trace.TraceInput,
		TraceOutput:     trace.TraceOutput,
		UserId:          trace.UserID,
		SessionId:       trace.SessionID,
		TotalCost:       trace.TotalCost,
		ModelParameters: trace.ModelParameters,
	}
}

func toProtoSpan(span *query.SpanReadModel) *tracespb.Span {
	return &tracespb.Span{
		TraceId:            span.TraceID,
		SpanId:             span.SpanID,
		ParentSpanId:       span.ParentSpanID,
		SpanName:           span.SpanName,
		SpanKind:           span.SpanKind,
		Timestamp:          timestamppb.New(span.Timestamp),
		Duration:           span.Duration,
		StatusCode:         span.StatusCode,
		StatusMessage:      span.StatusMessage,
		SpanAttributes:     span.SpanAttributes,
		ResourceAttributes: span.ResourceAttributes,
	}
}

func toProtoSpanTreeNode(node *query.SpanTreeNode) *tracespb.SpanTreeNode {
	pbNode := &tracespb.SpanTreeNode{
		Span:     toProtoSpan(&node.Span),
		Children: make([]*tracespb.SpanTreeNode, len(node.Children)),
	}

	for i, child := range node.Children {
		pbNode.Children[i] = toProtoSpanTreeNode(child)
	}

	return pbNode
}

// GetRichTrace retrieves a Langfuse-compatible trace with full details
func (s *Server) GetRichTrace(
	ctx context.Context,
	req *connect.Request[tracespb.GetRichTraceRequest],
) (*connect.Response[tracespb.GetRichTraceResponse], error) {
	// Get CQRS system from context
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Get the rich trace handler from the query bus
	// Note: This requires the RichTraceQueryHandler to be registered
	// For now, we'll use the existing trace query and transform it
	richTraceQuery := traceshandler.NewGetTraceByIDQuery(req.Msg.GetTraceId(), "", "")

	result, err := sys.QueryBus.Execute(ctx, richTraceQuery)
	if err != nil {
		logger.WithError(err).Error("failed to get rich trace")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	response, ok := result.(*query.Response)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}

	spans, ok := response.Data.([]query.SpanReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	if len(spans) == 0 {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}

	// Transform spans to rich trace format
	richTrace := transformToRichTrace(req.Msg.GetTraceId(), spans)

	return connect.NewResponse(&tracespb.GetRichTraceResponse{
		Trace: richTrace,
	}), nil
}

// ListRichTraces retrieves Langfuse-compatible traces with filtering
func (s *Server) ListRichTraces(
	ctx context.Context,
	req *connect.Request[tracespb.ListRichTracesRequest],
) (*connect.Response[tracespb.ListRichTracesResponse], error) {
	// Get CQRS system from context
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Parse time range
	from := time.Now().Add(-24 * time.Hour)
	if req.Msg.GetFromTime() != nil {
		from = req.Msg.GetFromTime().AsTime()
	}

	to := time.Time{}
	if req.Msg.GetToTime() != nil {
		to = req.Msg.GetToTime().AsTime()
	}

	// Build query
	limit := int(req.Msg.GetLimit())
	if limit <= 0 || limit > 1000 {
		limit = 100
	}

	// Use existing ListTracesQuery
	listQuery := traceshandler.NewListTracesQuery(
		"", // tenant_id - extract from context if needed
		from,
		to,
		func() string {
			if req.Msg.Model != nil {
				return *req.Msg.Model
			}
			return ""
		}(),
		func() string {
			if req.Msg.Provider != nil {
				return *req.Msg.Provider
			}
			return ""
		}(),
		"", // status_code
		func() string {
			if req.Msg.UserId != nil {
				return *req.Msg.UserId
			}
			return ""
		}(),
		"", // trace_id
	)
	listQuery.Limit = limit
	listQuery.Offset = int(req.Msg.GetOffset())

	result, err := sys.QueryBus.Execute(ctx, listQuery)
	if err != nil {
		logger.WithError(err).Error("failed to list rich traces")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	response, ok := result.(*query.Response)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}

	traces, ok := response.Data.([]query.TraceReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	// Transform to rich traces
	richTraces := make([]*tracespb.RichTrace, 0, len(traces))
	for _, trace := range traces {
		// For list view, we only include summary data
		// Full observations can be fetched via GetRichTrace
		richTrace := &tracespb.RichTrace{
			Id:        trace.TraceID,
			Timestamp: timestamppb.New(trace.StartTime),
			Latency:   float64(trace.TotalDuration) / 1e9, // Convert ns to seconds
			TotalCost: 0.0,                                // TODO: Calculate from spans
		}
		richTraces = append(richTraces, richTrace)
	}

	return connect.NewResponse(&tracespb.ListRichTracesResponse{
		Traces:     richTraces,
		TotalCount: int32(len(richTraces)),
	}), nil
}

// transformToRichTrace converts SpanReadModels to RichTrace format
func transformToRichTrace(traceID string, spans []query.SpanReadModel) *tracespb.RichTrace {
	if len(spans) == 0 {
		return &tracespb.RichTrace{Id: traceID}
	}

	// Find root span
	var rootSpan *query.SpanReadModel
	for i := range spans {
		if spans[i].ParentSpanID == "" {
			rootSpan = &spans[i]
			break
		}
	}

	if rootSpan == nil {
		rootSpan = &spans[0]
	}

	richTrace := &tracespb.RichTrace{
		Id:        traceID,
		Timestamp: timestamppb.New(rootSpan.Timestamp),
	}

	// Extract trace-level attributes from root span
	if name, ok := rootSpan.SpanAttributes["trace.name"]; ok {
		richTrace.Name = &name
	}
	if userID, ok := rootSpan.SpanAttributes["trace.user_id"]; ok {
		richTrace.UserId = &userID
	}
	if sessionID, ok := rootSpan.SpanAttributes["trace.session_id"]; ok {
		richTrace.SessionId = &sessionID
	}
	if env, ok := rootSpan.ResourceAttributes["deployment.environment"]; ok {
		richTrace.Environment = &env
	}
	if release, ok := rootSpan.ResourceAttributes["service.version"]; ok {
		richTrace.Release = &release
	}

	// Calculate total latency and cost
	var maxDuration int64
	var totalCost float64

	observations := make([]*tracespb.RichObservation, 0, len(spans))
	for i := range spans {
		obs := transformToRichObservation(&spans[i])
		observations = append(observations, obs)

		if spans[i].Duration > maxDuration {
			maxDuration = spans[i].Duration
		}

		if obs.TotalCost != nil {
			totalCost += *obs.TotalCost
		}
	}

	richTrace.Latency = float64(maxDuration) / 1e9 // Convert ns to seconds
	richTrace.TotalCost = totalCost
	richTrace.Observations = observations

	return richTrace
}

// transformToRichObservation converts a SpanReadModel to RichObservation
func transformToRichObservation(span *query.SpanReadModel) *tracespb.RichObservation {
	obs := &tracespb.RichObservation{
		Id:        span.SpanID,
		TraceId:   span.TraceID,
		Type:      getObservationType(span.SpanAttributes),
		Name:      &span.SpanName,
		StartTime: timestamppb.New(span.Timestamp),
	}

	// Calculate end time
	endTime := span.Timestamp.Add(time.Duration(span.Duration))
	obs.EndTime = timestamppb.New(endTime)

	// Calculate latency in seconds
	latency := float64(span.Duration) / 1e9
	obs.Latency = &latency

	// Set parent if exists
	if span.ParentSpanID != "" {
		obs.ParentObservationId = &span.ParentSpanID
	}

	// Extract model
	if model, ok := span.SpanAttributes["llm.model"]; ok {
		obs.Model = &model
	}

	// Extract observation level
	level := span.SpanAttributes["observation.level"]
	if level == "" {
		level = "DEFAULT"
	}
	obs.Level = &level

	// Extract status message
	if span.StatusMessage != "" {
		obs.StatusMessage = &span.StatusMessage
	}

	// Extract token usage
	if inputTokens, ok := span.SpanAttributes["llm.tokens.input"]; ok {
		if val, err := parseInt64(inputTokens); err == nil {
			obs.InputTokens = &val
		}
	}
	if outputTokens, ok := span.SpanAttributes["llm.tokens.output"]; ok {
		if val, err := parseInt64(outputTokens); err == nil {
			obs.OutputTokens = &val
		}
	}
	if totalTokens, ok := span.SpanAttributes["llm.tokens.total"]; ok {
		if val, err := parseInt64(totalTokens); err == nil {
			obs.TotalTokens = &val
		}
	}

	// Extract costs
	if inputCost, ok := span.SpanAttributes["llm.cost.input"]; ok {
		if val, err := parseFloat64(inputCost); err == nil {
			obs.InputCost = &val
		}
	}
	if outputCost, ok := span.SpanAttributes["llm.cost.output"]; ok {
		if val, err := parseFloat64(outputCost); err == nil {
			obs.OutputCost = &val
		}
	}
	if totalCost, ok := span.SpanAttributes["llm.cost.total"]; ok {
		if val, err := parseFloat64(totalCost); err == nil {
			obs.TotalCost = &val
		}
	}

	return obs
}

// getObservationType extracts or infers the observation type
func getObservationType(attrs map[string]string) string {
	if obsType, ok := attrs["observation.type"]; ok {
		return obsType
	}
	return "SPAN" // Default
}

// Helper functions to parse string values
func parseInt64(s string) (int64, error) {
	var val int64
	_, err := fmt.Sscanf(s, "%d", &val)
	return val, err
}

func parseFloat64(s string) (float64, error) {
	var val float64
	_, err := fmt.Sscanf(s, "%f", &val)
	return val, err
}
