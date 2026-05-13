package v1

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cqrs"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	traceshandler "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	"github.com/everstacklabs/everstack/internal/query/handlers/traces/enhanced"
	"github.com/everstacklabs/everstack/internal/telemetry/scores"
	tracespb "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1"
	tracesconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/traces/v1/tracesconnect"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Server implements the TracesService gRPC server
type Server struct {
	ctx           context.Context
	scoreRecorder *scores.Recorder
}

// CreateServerWithContext creates a new traces gRPC server with context
func CreateServerWithContext(ctx context.Context) *Server {
	return &Server{ctx: ctx}
}

// SetScoreRecorder sets the score recorder for scoring RPCs
func (s *Server) SetScoreRecorder(recorder *scores.Recorder) {
	s.scoreRecorder = recorder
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

	offset := int(req.Msg.GetOffset())
	if offset < 0 {
		offset = 0
	}

	sent := make(map[string]bool, 1024) // Track trace_id

	// Send initial batch
	correlationID := req.Msg.GetCorrelationId()
	listQuery := traceshandler.NewListTracesQuery(
		contextkeys.GetTenantID(ctx),
		from,
		to,
		req.Msg.GetModel(),
		req.Msg.GetProvider(),
		req.Msg.GetStatusCode(),
		correlationID,
		"", // userID
		"", // traceID for tracking
	)
	listQuery.Limit = limit
	listQuery.Offset = offset

	// Apply multi-dimension filters (P0.3)
	if req.Msg.UserId != nil {
		listQuery.FilterUserID = *req.Msg.UserId
	}
	if req.Msg.SessionId != nil {
		listQuery.FilterSessionID = *req.Msg.SessionId
	}
	if req.Msg.ThreadId != nil {
		listQuery.FilterThreadID = *req.Msg.ThreadId
	}
	if req.Msg.Query != nil {
		listQuery.FullTextQuery = *req.Msg.Query
	}
	if len(req.Msg.Metadata) > 0 {
		listQuery.Metadata = req.Msg.Metadata
	}
	if req.Msg.Environment != nil {
		listQuery.Environment = *req.Msg.Environment
	}
	if len(req.Msg.Tags) > 0 {
		listQuery.Tags = req.Msg.Tags
	}
	if req.Msg.MinCost != nil {
		listQuery.MinCost = req.Msg.MinCost
	}
	if req.Msg.MaxCost != nil {
		listQuery.MaxCost = req.Msg.MaxCost
	}
	if req.Msg.MinDurationNs != nil {
		listQuery.MinDurationNs = req.Msg.MinDurationNs
	}
	if req.Msg.MaxDurationNs != nil {
		listQuery.MaxDurationNs = req.Msg.MaxDurationNs
	}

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
	// Skip tail loop if 'to' is provided (historical/paused mode) OR if offset > 0 (pagination request)
	if !to.IsZero() || offset > 0 {
		logger.WithFields("to_provided", !to.IsZero(), "offset", offset).Debug("skipping tail loop (historical mode or pagination)")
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
			correlationID := req.Msg.GetCorrelationId()
			tailQuery := traceshandler.NewListTracesQuery(
				contextkeys.GetTenantID(ctx),
				lookbackFrom,
				time.Time{}, // no 'to' for live mode
				req.Msg.GetModel(),
				req.Msg.GetProvider(),
				req.Msg.GetStatusCode(),
				correlationID,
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

// GetTrace retrieves a single aggregated Trace by ID
func (s *Server) GetTrace(
	ctx context.Context,
	req *connect.Request[tracespb.GetTraceRequest],
) (*connect.Response[tracespb.GetTraceResponse], error) {
	// Get CQRS system from context
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	getTraceQuery := traceshandler.NewGetTraceQuery(req.Msg.GetTraceId(), "", "")

	result, err := sys.QueryBus.Execute(ctx, getTraceQuery)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("trace not found: %s", req.Msg.GetTraceId()))
		}
		logger.WithError(err).Error("failed to get trace")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	response, ok := result.(*query.Response)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}

	trace, ok := response.Data.(query.TraceReadModel)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	pbTrace := toProtoTrace(&trace)

	return connect.NewResponse(&tracespb.GetTraceResponse{
		Trace: pbTrace,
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
	// Determine status based on root span's status (not error count)
	// This ensures non-critical errors (like cache misses) don't mark the trace as failed
	status := "success"
	if strings.EqualFold(trace.RootStatus, "error") {
		status = "error"
	}

	return &tracespb.Trace{
		TraceId:        trace.TraceID,
		StartTime:      timestamppb.New(trace.StartTime),
		EndTime:        timestamppb.New(trace.EndTime),
		TotalDuration:  trace.TotalDuration, // int64 matches proto definition
		ErrorCount:     int32(trace.ErrorCount),
		RequestedModel: trace.RequestedModel,
		ServedModel:    trace.ServedModel,
		LlmModel:       trace.LLMModel,
		Provider:       trace.Provider,
		TenantId:       trace.TenantID,
		SpanCount:      int32(trace.SpanCount),
		Status:         status,
		// Rich trace fields
		TraceInput:      trace.TraceInput,
		TraceOutput:     trace.TraceOutput,
		UserId:          trace.UserID,
		SessionId:       trace.SessionID,
		ThreadId:        trace.ThreadID,
		TotalCost:       trace.TotalCost,
		ModelParameters: trace.ModelParameters,
	}
}

func toProtoSpan(span *query.SpanReadModel) *tracespb.Span {
	// Convert events
	var events []*tracespb.SpanEvent
	for _, e := range span.Events {
		events = append(events, &tracespb.SpanEvent{
			Timestamp:  timestamppb.New(e.Timestamp),
			Name:       e.Name,
			Attributes: e.Attributes,
		})
	}

	return &tracespb.Span{
		TraceId:            span.TraceID,
		SpanId:             span.SpanID,
		ParentSpanId:       span.ParentSpanID,
		SpanName:           span.SpanName,
		SpanKind:           span.SpanKind,
		Timestamp:          timestamppb.New(span.Timestamp),
		Duration:           span.Duration, // Already int64 from ClickHouse Int64
		StatusCode:         span.StatusCode,
		StatusMessage:      span.StatusMessage,
		SpanAttributes:     span.SpanAttributes,
		ResourceAttributes: span.ResourceAttributes,
		Events:             events,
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
		"", // correlation_id - not available in ListRichTracesRequest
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
	if req.Msg.SessionId != nil {
		listQuery.FilterSessionID = *req.Msg.SessionId
	}
	if req.Msg.ThreadId != nil {
		listQuery.FilterThreadID = *req.Msg.ThreadId
	}
	if req.Msg.Query != nil {
		listQuery.FullTextQuery = *req.Msg.Query
	}
	if len(req.Msg.Metadata) > 0 {
		listQuery.Metadata = req.Msg.Metadata
	}
	if req.Msg.Environment != nil {
		listQuery.Environment = *req.Msg.Environment
	}
	if len(req.Msg.Tags) > 0 {
		listQuery.Tags = req.Msg.Tags
	}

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
			TotalCost: trace.TotalCost,
		}
		if trace.UserID != "" {
			userID := trace.UserID
			richTrace.UserId = &userID
		}
		if trace.SessionID != "" {
			sessionID := trace.SessionID
			richTrace.SessionId = &sessionID
		}
		if trace.ThreadID != "" {
			threadID := trace.ThreadID
			richTrace.ThreadId = &threadID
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
	inputTokens, ok := span.SpanAttributes["llm.tokens.input"]
	if !ok {
		inputTokens, ok = span.SpanAttributes["agent.tokens.input"]
	}
	if ok {
		if val, err := parseInt64(inputTokens); err == nil {
			obs.InputTokens = &val
		}
	}
	outputTokens, ok := span.SpanAttributes["llm.tokens.output"]
	if !ok {
		outputTokens, ok = span.SpanAttributes["agent.tokens.output"]
	}
	if ok {
		if val, err := parseInt64(outputTokens); err == nil {
			obs.OutputTokens = &val
		}
	}
	totalTokens, ok := span.SpanAttributes["llm.tokens.total"]
	if !ok {
		totalTokens, ok = span.SpanAttributes["agent.tokens.total"]
	}
	if ok {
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

// toProtoPerformanceMetrics converts internal PerformanceMetricsData to the proto type.
func toProtoPerformanceMetrics(m *enhanced.PerformanceMetricsData) *tracespb.PerformanceMetrics {
	if m == nil {
		return nil
	}
	pb := &tracespb.PerformanceMetrics{}
	if m.QueueTimeNs > 0 {
		v := m.QueueTimeNs
		pb.QueueTimeNs = &v
	}
	if m.ProcessingTimeNs > 0 {
		v := m.ProcessingTimeNs
		pb.ProcessingTimeNs = &v
	}
	if m.NetworkLatencyNs > 0 {
		v := m.NetworkLatencyNs
		pb.NetworkLatencyNs = &v
	}
	if m.SerializationTimeNs > 0 {
		v := m.SerializationTimeNs
		pb.SerializationTimeNs = &v
	}
	if m.DbQueryTimeNs > 0 {
		v := m.DbQueryTimeNs
		pb.DbQueryTimeNs = &v
	}
	if m.CacheLookupTimeNs > 0 {
		v := m.CacheLookupTimeNs
		pb.CacheLookupTimeNs = &v
	}
	if m.LlmTTFTNs > 0 {
		v := m.LlmTTFTNs
		pb.LlmTimeToFirstTokenNs = &v
	}
	if m.LlmTimePerTokenNs > 0 {
		v := m.LlmTimePerTokenNs
		pb.LlmTimePerTokenNs = &v
	}
	return pb
}

// toProtoPerformanceEntry converts a PerformanceEntry to its proto form.
func toProtoPerformanceEntry(e *enhanced.PerformanceEntry) *tracespb.PerformanceBreakdownEntry {
	if e == nil {
		return nil
	}
	pb := &tracespb.PerformanceBreakdownEntry{
		Metrics:           toProtoPerformanceMetrics(&e.Metrics),
		PercentageOfTotal: e.PercentageOfTotal,
	}
	if e.Node != nil {
		pb.Node = e.Node
	}
	if e.ObservationType != nil {
		pb.ObservationType = e.ObservationType
	}
	if e.ObservationID != nil {
		pb.ObservationId = e.ObservationID
	}
	return pb
}

// toProtoResourceMetrics converts internal ResourceMetricsData to the proto type.
func toProtoResourceMetrics(m *traceshandler.ResourceMetricsData) *tracespb.ResourceMetrics {
	if m == nil {
		return nil
	}
	pb := &tracespb.ResourceMetrics{}
	if m.MemoryUsedBytes != nil {
		pb.MemoryUsedBytes = m.MemoryUsedBytes
	}
	if m.MemoryAllocatedBytes != nil {
		pb.MemoryAllocatedBytes = m.MemoryAllocatedBytes
	}
	if m.CpuUsagePercent != nil {
		pb.CpuUsagePercent = m.CpuUsagePercent
	}
	if m.NetworkBytesSent != nil {
		pb.NetworkBytesSent = m.NetworkBytesSent
	}
	if m.NetworkBytesReceived != nil {
		pb.NetworkBytesReceived = m.NetworkBytesReceived
	}
	if m.DiskReadBytes != nil {
		pb.DiskReadBytes = m.DiskReadBytes
	}
	if m.DiskWriteBytes != nil {
		pb.DiskWriteBytes = m.DiskWriteBytes
	}
	if m.ThreadCount != nil {
		pb.ThreadCount = m.ThreadCount
	}
	return pb
}

// toProtoEnhancedObservation converts EnhancedObservationResult to protobuf message
func toProtoEnhancedObservation(obs *enhanced.EnhancedObservationResult) *tracespb.EnhancedObservation {
	pbObs := &tracespb.EnhancedObservation{
		Id:            obs.ID,
		TraceId:       obs.TraceID,
		Name:          &obs.Name,
		StartTime:     timestamppb.New(time.Unix(0, obs.StartTime)),
		StatusMessage: &obs.StatusMessage,
	}

	// Set optional fields
	if obs.EndTime != nil {
		pbObs.EndTime = timestamppb.New(time.Unix(0, *obs.EndTime))
	}
	if obs.ParentObservationID != "" {
		pbObs.ParentObservationId = &obs.ParentObservationID
	}
	if obs.Step != nil {
		pbObs.Step = obs.Step
	}
	if obs.Node != nil {
		pbObs.Node = obs.Node
	}
	if obs.ObservationType != nil {
		pbObs.Type = *obs.ObservationType
	}

	// Calculate latency
	if obs.Duration > 0 {
		latency := float64(obs.Duration) / 1e9
		pbObs.Latency = &latency
	}

	// Add I/O data if included
	if obs.InputData != nil || obs.OutputData != nil {
		pbObs.Io = &tracespb.ObservationIO{}
		if obs.InputData != nil {
			pbObs.Io.InputData = obs.InputData
		}
		if obs.OutputData != nil {
			pbObs.Io.OutputData = obs.OutputData
		}
		if obs.InputTokens != nil {
			pbObs.Io.InputTokens = obs.InputTokens
		}
		if obs.OutputTokens != nil {
			pbObs.Io.OutputTokens = obs.OutputTokens
		}
		if obs.TotalTokens != nil {
			pbObs.Io.TotalTokens = obs.TotalTokens
		}
	}

	// Add performance metrics if included
	if obs.QueueTimeNs != nil || obs.ProcessingTimeNs != nil {
		pbObs.Performance = &tracespb.PerformanceMetrics{}
		if obs.QueueTimeNs != nil {
			pbObs.Performance.QueueTimeNs = obs.QueueTimeNs
		}
		if obs.ProcessingTimeNs != nil {
			pbObs.Performance.ProcessingTimeNs = obs.ProcessingTimeNs
		}
		if obs.NetworkLatencyNs != nil {
			pbObs.Performance.NetworkLatencyNs = obs.NetworkLatencyNs
		}
		if obs.LlmTTFTNs != nil {
			pbObs.Performance.LlmTimeToFirstTokenNs = obs.LlmTTFTNs
		}
	}

	// Add resource metrics if included
	if obs.MemoryUsedBytes != nil || obs.CpuUsagePercent != nil {
		pbObs.Resources = &tracespb.ResourceMetrics{}
		if obs.MemoryUsedBytes != nil {
			pbObs.Resources.MemoryUsedBytes = obs.MemoryUsedBytes
		}
		if obs.CpuUsagePercent != nil {
			pbObs.Resources.CpuUsagePercent = obs.CpuUsagePercent
		}
	}

	// Add workflow metadata if available
	if obs.WorkflowID != nil {
		pbObs.Workflow = &tracespb.WorkflowMetadata{
			WorkflowId: obs.WorkflowID,
		}
		if obs.WorkflowType != nil {
			pbObs.Workflow.WorkflowType = obs.WorkflowType
		}
		if obs.WorkflowName != nil {
			pbObs.Workflow.WorkflowName = obs.WorkflowName
		}
	}

	return pbObs
}

// ============================================================================
// Enhanced Observability Endpoints
// ============================================================================

// StreamEnhancedObservations streams observations with workflow and performance data
func (s *Server) StreamEnhancedObservations(
	ctx context.Context,
	req *connect.Request[tracespb.StreamEnhancedObservationsRequest],
	stream *connect.ServerStream[tracespb.EnhancedObservation],
) error {
	// Get CQRS system from context
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}

	// Build enhanced observation query from request
	enhancedQuery := &enhanced.EnhancedObservationQuery{
		TraceID:          req.Msg.GetTraceId(),
		WorkflowID:       req.Msg.GetWorkflowId(),
		ObservationTypes: req.Msg.GetObservationTypes(),
		Nodes:            req.Msg.GetNodes(),
		IncludeIO:        req.Msg.GetIncludeIo(),
		IncludePerf:      req.Msg.GetIncludePerformance(),
		IncludeResources: req.Msg.GetIncludeResources(),
	}

	// Set min/max step filters if provided
	if req.Msg.MinStep != nil {
		minStep := *req.Msg.MinStep
		enhancedQuery.MinStep = &minStep
	}
	if req.Msg.MaxStep != nil {
		maxStep := *req.Msg.MaxStep
		enhancedQuery.MaxStep = &maxStep
	}

	// Execute query via query bus
	result, err := sys.QueryBus.Execute(ctx, enhancedQuery)
	if err != nil {
		logger.WithError(err).Error("failed to execute enhanced observation query")
		return connect.NewError(connect.CodeInternal, err)
	}

	// Type assert result
	response, ok := result.(*query.Response)
	if !ok {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}

	observations, ok := response.Data.([]enhanced.EnhancedObservationResult)
	if !ok {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	// Stream observations to client
	for _, obs := range observations {
		pbObs := toProtoEnhancedObservation(&obs)
		if err := stream.Send(pbObs); err != nil {
			logger.WithError(err).Error("failed to send enhanced observation to client")
			return err
		}
	}

	return nil
}

// GetWorkflowMetrics retrieves aggregated workflow performance metrics
func (s *Server) GetWorkflowMetrics(
	ctx context.Context,
	req *connect.Request[tracespb.GetWorkflowMetricsRequest],
) (*connect.Response[tracespb.GetWorkflowMetricsResponse], error) {
	// TODO: Implement WorkflowMetricsQuery and execute via query bus
	logger.Warn("GetWorkflowMetrics not yet fully implemented")
	return nil, connect.NewError(connect.CodeUnimplemented, fmt.Errorf("GetWorkflowMetrics not yet implemented"))
}

// ListObservationsByStep retrieves observations ordered by execution step
func (s *Server) ListObservationsByStep(
	ctx context.Context,
	req *connect.Request[tracespb.ListObservationsByStepRequest],
) (*connect.Response[tracespb.ListObservationsByStepResponse], error) {
	// TODO: Implement query for step-based observation listing
	logger.Warn("ListObservationsByStep not yet fully implemented")
	return nil, connect.NewError(connect.CodeUnimplemented, fmt.Errorf("ListObservationsByStep not yet implemented"))
}

// GetObservationIO retrieves input/output data for specific observations
func (s *Server) GetObservationIO(
	ctx context.Context,
	req *connect.Request[tracespb.GetObservationIORequest],
) (*connect.Response[tracespb.GetObservationIOResponse], error) {
	// TODO: Query otel_observation_io table
	logger.Warn("GetObservationIO not yet fully implemented")
	return nil, connect.NewError(connect.CodeUnimplemented, fmt.Errorf("GetObservationIO not yet implemented"))
}

// GetTraceAnalytics retrieves pre-aggregated trace statistics
func (s *Server) GetTraceAnalytics(
	ctx context.Context,
	req *connect.Request[tracespb.GetTraceAnalyticsRequest],
) (*connect.Response[tracespb.GetTraceAnalyticsResponse], error) {
	// TODO: Implement BatchAnalyticsHandler query
	logger.Warn("GetTraceAnalytics not yet fully implemented")
	return nil, connect.NewError(connect.CodeUnimplemented, fmt.Errorf("GetTraceAnalytics not yet implemented"))
}

// GetPerformanceBreakdown retrieves detailed performance analysis
func (s *Server) GetPerformanceBreakdown(
	ctx context.Context,
	req *connect.Request[tracespb.GetPerformanceBreakdownRequest],
) (*connect.Response[tracespb.GetPerformanceBreakdownResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	traceID := req.Msg.GetTraceId()
	if traceID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("trace_id is required"))
	}

	q := &enhanced.PerformanceBreakdownQuery{
		TraceID:       traceID,
		ObservationID: req.Msg.GetObservationId(),
		GroupByNode:   req.Msg.GetGroupByNode(),
		GroupByType:   req.Msg.GetGroupByType(),
	}

	result, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		logger.WithError(err).Error("failed to execute performance breakdown query")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	response, ok := result.(*query.Response)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}
	br, ok := response.Data.(*enhanced.PerformanceBreakdownResult)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	pbResp := &tracespb.GetPerformanceBreakdownResponse{
		TotalMetrics: toProtoPerformanceMetrics(&br.TotalMetrics),
		Entries:      make([]*tracespb.PerformanceBreakdownEntry, 0, len(br.Entries)),
	}
	for _, e := range br.Entries {
		pbResp.Entries = append(pbResp.Entries, toProtoPerformanceEntry(&e))
	}
	return connect.NewResponse(pbResp), nil
}

// GetResourceUtilization retrieves resource usage over time
func (s *Server) GetResourceUtilization(
	ctx context.Context,
	req *connect.Request[tracespb.GetResourceUtilizationRequest],
) (*connect.Response[tracespb.GetResourceUtilizationResponse], error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && s.ctx != nil {
		sys, err = cqrs.GetSystemFromContext(s.ctx)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	traceID := req.Msg.GetTraceId()
	if traceID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("trace_id is required"))
	}

	q := &traceshandler.ResourceUtilizationQuery{
		TraceID:       traceID,
		GranularityMs: req.Msg.GetGranularityMs(),
	}
	if req.Msg.FromTime != nil {
		from := req.Msg.FromTime.AsTime()
		q.FromTime = &from
	}
	if req.Msg.ToTime != nil {
		to := req.Msg.ToTime.AsTime()
		q.ToTime = &to
	}

	result, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		logger.WithError(err).Error("failed to execute resource utilization query")
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	response, ok := result.(*query.Response)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid response type"))
	}
	ru, ok := response.Data.(*traceshandler.ResourceUtilizationResult)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("invalid data type"))
	}

	pbResp := &tracespb.GetResourceUtilizationResponse{
		PeakUtilization:    toProtoResourceMetrics(&ru.Peak),
		AverageUtilization: toProtoResourceMetrics(&ru.Average),
		Points:             make([]*tracespb.ResourceUtilizationPoint, 0, len(ru.Points)),
	}
	for _, p := range ru.Points {
		pbResp.Points = append(pbResp.Points, &tracespb.ResourceUtilizationPoint{
			Timestamp:          timestamppb.New(p.Timestamp),
			Metrics:            toProtoResourceMetrics(&p.Metrics),
			ActiveObservations: p.ActiveObservations,
		})
	}
	return connect.NewResponse(pbResp), nil
}

// ============================================================================
// Score Management Endpoints (P0.5)
// ============================================================================

// GetTraceScores retrieves all scores for a trace
func (s *Server) GetTraceScores(
	ctx context.Context,
	req *connect.Request[tracespb.GetTraceScoresRequest],
) (*connect.Response[tracespb.GetTraceScoresResponse], error) {
	if s.scoreRecorder == nil {
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("score recorder not configured"))
	}

	traceID := req.Msg.GetTraceId()
	if traceID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("trace_id is required"))
	}

	scoresList, err := s.scoreRecorder.GetScoresByTrace(ctx, traceID)
	if err != nil {
		logger.WithFields("trace_id", traceID, "error", err.Error()).Error("failed to get scores")
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get scores: %w", err))
	}

	pbScores := make([]*tracespb.Score, 0, len(scoresList))
	for _, score := range scoresList {
		pbScores = append(pbScores, toProtoScore(score))
	}

	return connect.NewResponse(&tracespb.GetTraceScoresResponse{
		Scores: pbScores,
	}), nil
}

// CreateScore creates a new score for a trace
func (s *Server) CreateScore(
	ctx context.Context,
	req *connect.Request[tracespb.CreateScoreRequest],
) (*connect.Response[tracespb.CreateScoreResponse], error) {
	if s.scoreRecorder == nil {
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("score recorder not configured"))
	}

	traceID := req.Msg.GetTraceId()
	if traceID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("trace_id is required"))
	}
	if req.Msg.GetName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("name is required"))
	}

	// Build score from request
	score := &scores.Score{
		TraceID:  traceID,
		Name:     req.Msg.GetName(),
		Source:   scores.ScoreSource(req.Msg.GetSource()),
		DataType: scores.ScoreDataType(req.Msg.GetDataType()),
	}

	if req.Msg.ObservationId != nil {
		score.ObservationID = *req.Msg.ObservationId
	}
	if req.Msg.NumericValue != nil {
		score.NumericValue = req.Msg.NumericValue
	}
	if req.Msg.StringValue != nil {
		score.StringValue = req.Msg.StringValue
	}
	if req.Msg.BooleanValue != nil {
		score.BooleanValue = req.Msg.BooleanValue
		// Also set numeric value for boolean scores
		numVal := 0.0
		if *req.Msg.BooleanValue {
			numVal = 1.0
		}
		score.NumericValue = &numVal
	}
	if req.Msg.Comment != nil {
		score.Comment = *req.Msg.Comment
	}

	if err := scores.ValidateFixAttemptVerdict(score); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	if err := s.scoreRecorder.Record(ctx, score); err != nil {
		logger.WithFields("trace_id", traceID, "error", err.Error()).Error("failed to create score")
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to create score: %w", err))
	}

	return connect.NewResponse(&tracespb.CreateScoreResponse{
		Score: toProtoScore(score),
	}), nil
}

// DeleteScore deletes a score
func (s *Server) DeleteScore(
	ctx context.Context,
	req *connect.Request[tracespb.DeleteScoreRequest],
) (*connect.Response[tracespb.DeleteScoreResponse], error) {
	if s.scoreRecorder == nil {
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("score recorder not configured"))
	}

	scoreID := req.Msg.GetScoreId()
	traceID := req.Msg.GetTraceId()
	if scoreID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("score_id is required"))
	}
	if traceID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("trace_id is required"))
	}

	if err := s.scoreRecorder.Delete(ctx, scoreID, traceID); err != nil {
		logger.WithFields("score_id", scoreID, "trace_id", traceID, "error", err.Error()).Error("failed to delete score")
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to delete score: %w", err))
	}

	return connect.NewResponse(&tracespb.DeleteScoreResponse{}), nil
}

// toProtoScore converts a score to protobuf Score
func toProtoScore(score *scores.Score) *tracespb.Score {
	pbScore := &tracespb.Score{
		Id:        score.ID,
		TraceId:   score.TraceID,
		Timestamp: timestamppb.New(score.Timestamp),
		CreatedAt: timestamppb.New(score.CreatedAt),
		UpdatedAt: timestamppb.New(score.UpdatedAt),
		Name:      score.Name,
		Source:    string(score.Source),
		DataType:  string(score.DataType),
	}
	if score.ObservationID != "" {
		pbScore.ObservationId = &score.ObservationID
	}
	if score.NumericValue != nil {
		pbScore.NumericValue = score.NumericValue
	}
	if score.StringValue != nil {
		pbScore.StringValue = score.StringValue
	}
	if score.BooleanValue != nil {
		pbScore.BooleanValue = score.BooleanValue
	}
	if score.Comment != "" {
		pbScore.Comment = &score.Comment
	}
	if score.AuthorUserID != "" {
		pbScore.AuthorUserId = &score.AuthorUserID
	}
	return pbScore
}
