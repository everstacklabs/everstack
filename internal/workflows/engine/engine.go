package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/inferenceusage"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/handlers/gateway/cache"
	"github.com/everstacklabs/everstack/internal/lib/handlers/gateway/fastpath"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/telemetry"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"go.opentelemetry.io/otel/attribute"
)

// EngineDeps holds external dependencies needed by the engine.
type EngineDeps struct {
	Registry *gw.Registry
	Router   *gw.Router
	Ctx      context.Context // Server context with CQRS system
}

// Engine orchestrates the execution of a workflow DAG.
type Engine struct {
	deps      *EngineDeps
	executors map[string]NodeExecutor
}

// NewEngine creates a new workflow execution engine and registers all node executors.
func NewEngine(deps *EngineDeps) *Engine {
	e := &Engine{
		deps:      deps,
		executors: make(map[string]NodeExecutor),
	}
	return e
}

// RegisterExecutor registers a node executor for a given node type.
func (e *Engine) RegisterExecutor(executor NodeExecutor) {
	e.executors[executor.NodeType()] = executor
}

// Execute traverses the workflow DAG starting from the start node,
// executing each node and emitting events via the execution context's OnEvent callback.
func (e *Engine) Execute(ctx context.Context, graph *Graph, ec *ExecutionContext) error {
	if ec != nil && ec.TenantID != "" {
		ctx = contextkeys.WithTenantID(ctx, ec.TenantID)
	}
	if retention.Enabled(ctx) {
		return retention.ErrContentPersistence
	}
	if graph.StartID == "" {
		return fmt.Errorf("workflow has no start node")
	}
	target, err := ec.Test.prepare(graph)
	if err != nil {
		return err
	}

	// Standard cross-module session: a workflow's runs share one session (the
	// workflow definition is the logical group), so every invocation groups
	// together in the Sessions view. A caller-supplied session_id/user_id in
	// request metadata overrides. Stamped before the root span so the run span
	// and all node spans inherit trace.session_id / trace.user_id.
	wfSession := ec.WorkflowID
	if s := ec.Metadata["session_id"]; s != "" {
		wfSession = s
	}
	ctx = telemetry.WithSession(ctx, wfSession, ec.Metadata["user_id"])

	// Workflow-run root span (traces-module-replan M1-T1). Node spans nest under
	// it via runCtx; the per-node Ledger/NodeTimings already kept below now also
	// surface as a real trace tree.
	runCtx, runSpan := telemetry.StartWorkflowRunSpan(ctx, ec.WorkflowID, ec.ExecutionID, ec.TenantID)
	defer runSpan.End()
	ctx, finishUsage := inferenceusage.Scope(runCtx, ec.Usage())
	defer finishUsage()
	defer func() { inferenceusage.AnnotateSpan(runSpan, ec.Usage().Calls()) }()

	emitEvent := func(evt ExecutionEvent) {
		evt.Timestamp = time.Now()
		if ec.OnEvent != nil {
			if err := ec.OnEvent(evt); err != nil {
				logger.WithFields("event_type", evt.Type, "node_id", evt.NodeID, "error", err.Error()).
					Warn("failed to emit execution event")
			}
		}
	}

	privacy := NewRunPrivacy(graph, ec.Metadata)
	visited := make(map[string]bool)
	currentNode := graph.Nodes[graph.StartID]

	for currentNode != nil {
		select {
		case <-ctx.Done():
			emitEvent(ExecutionEvent{
				Type:  "error",
				Error: "execution cancelled",
			})
			return ctx.Err()
		default:
		}

		// Cycle detection
		if target != nil && currentNode == target.owner {
			currentNode = target.tool
		}
		if target != nil && !target.allowed[currentNode.ID] {
			return fmt.Errorf("this branch does not reach test target %q", ec.Test.StopAfter)
		}
		if visited[currentNode.ID] {
			emitEvent(ExecutionEvent{
				Type:   "error",
				NodeID: currentNode.ID,
				Error:  fmt.Sprintf("cycle detected at node %s", currentNode.ID),
			})
			return fmt.Errorf("cycle detected at node %s", currentNode.ID)
		}
		visited[currentNode.ID] = true

		// Find executor for this node type
		executor, ok := e.executors[currentNode.Type]
		if !ok && ec.Test == nil {
			emitEvent(ExecutionEvent{
				Type:      "node.error",
				NodeID:    currentNode.ID,
				NodeType:  currentNode.Type,
				NodeLabel: currentNode.Label,
				Error:     fmt.Sprintf("no executor for node type: %s", currentNode.Type),
			})
			return fmt.Errorf("no executor for node type: %s", currentNode.Type)
		}

		// Emit node.started
		emitEvent(ExecutionEvent{
			Type:      "node.started",
			NodeID:    currentNode.ID,
			NodeType:  currentNode.Type,
			NodeLabel: currentNode.Label,
		})

		// Execute the node (wrapped in a per-node span that nests under the run).
		nodeCtx, nodeSpan := telemetry.StartWorkflowNodeSpan(ctx, currentNode.ID, currentNode.Type, currentNode.Label)
		ec.ClearNodeData()
		before := ec.Usage().Len()
		nodeStart := time.Now()
		var result NodeResult
		var substituted bool
		if target != nil && currentNode == target.tool {
			result = target.runTool(nodeCtx, e.executors["agent"], ec)
			substituted = true
		} else {
			result, substituted = ec.substitute(currentNode)
		}
		if !substituted {
			if executor == nil {
				result.Error = fmt.Errorf("no executor for node type: %s", currentNode.Type)
			} else {
				result = executor.Execute(nodeCtx, currentNode, ec)
			}
		}
		durationMs := time.Since(nodeStart).Milliseconds()
		ec.NodeTimings[currentNode.ID] = durationMs
		nodeSpan.SetAttributes(attribute.Int64(attrs.LatencyMs, durationMs))

		// Include failed calls and nested tools. Per-node output can still
		// expose the final provider answer independently.
		nodeCalls := ec.Usage().Since(before)
		WriteUsage(ec.NodeData, nodeCalls)
		inferenceusage.AnnotateSpan(nodeSpan, nodeCalls)

		// Record node output in the execution ledger
		outputData := result.Output
		if outputData == nil {
			outputData = make(map[string]interface{})
		}
		outputStatus := "success"
		var recovery *GraphNode
		if result.Error != nil {
			outputStatus = "error"
			// Pinned agent replies still exercise the output schema and error
			// route. Isolation failures always stop, even on recoverable nodes.
			// A child can return a wrapped isolation error even when this
			// parent node itself was allowed to run in isolation.
			recoverable := !errors.Is(result.Error, errUnpinned) && (!substituted || currentNode.Type == "agent")
			if recoverable && ctx.Err() == nil && contract.CanRouteError(currentNode.Type) && currentNode.GetConfigString("onError") == "branch" {
				recovery = graph.ResolveNextNode(currentNode.ID, "error")
				if recovery != nil {
					result.NextHandle = "error"
					outputData = map[string]any{"error": result.Error.Error(), "nodeId": currentNode.ID}
					ec.RecoveredError = true
				}
			}
		}
		ec.SetNodeData("handle", result.NextHandle)
		ec.Ledger.Record(&NodeOutput{
			NodeID:     currentNode.ID,
			NodeType:   currentNode.Type,
			NodeLabel:  currentNode.Label,
			Status:     outputStatus,
			Handle:     result.NextHandle,
			Data:       outputData,
			StartedAt:  nodeStart,
			DurationMs: durationMs,
		})

		if result.Error != nil {
			nodeData := copyMap(ec.NodeData)
			if recovery != nil {
				nodeData["recovered"] = "true"
			}
			emitEvent(ExecutionEvent{
				Type:       "node.error",
				NodeID:     currentNode.ID,
				NodeType:   currentNode.Type,
				NodeLabel:  currentNode.Label,
				Error:      result.Error.Error(),
				DurationMs: durationMs,
				Data:       nodeData,
			})

			logger.WithCategory(logger.CategoryOperational).WithContext(nodeCtx).
				WithLogEvent(logger.EventWorkflowNodeError).
				WithPayload(
					logger.NewPayload().
						WithWorkflowExecution(ec.ExecutionID, ec.WorkflowID, ec.CorrelationID, ec.TenantID).
						WithWorkflowNode(currentNode.ID, currentNode.Type, currentNode.Label, durationMs, privacy.LogData(nodeData)).
						Build(),
				).
				Error("workflow node error")

			telemetry.RecordError(nodeSpan, errors.New(privacy.Text(result.Error.Error())))
			nodeSpan.End()
			if recovery != nil && (ec.Test == nil || ec.Test.StopAfter != currentNode.ID) {
				currentNode = recovery
				continue
			}
			return fmt.Errorf("node %s (%s) failed: %w", currentNode.ID, currentNode.Type, result.Error)
		}

		if currentNode.Type == "agent" || currentNode.Type == "provider" {
			ec.ServedModel = ec.NodeData["model"]
			ec.ServedProvider = ec.NodeData["provider"]
		}
		// Emit node.completed
		nodeData := copyMap(ec.NodeData)
		streamData := nodeData
		if ec.Test != nil {
			streamData = testOutput(copyMap(nodeData), outputData, currentNode.Type)
		}
		emitEvent(ExecutionEvent{
			Type:       "node.completed",
			NodeID:     currentNode.ID,
			NodeType:   currentNode.Type,
			NodeLabel:  currentNode.Label,
			DurationMs: durationMs,
			Data:       streamData,
		})

		logger.WithCategory(logger.CategoryOperational).WithContext(nodeCtx).
			WithLogEvent(logger.EventWorkflowNodeCompleted).
			WithPayload(
				logger.NewPayload().
					WithWorkflowExecution(ec.ExecutionID, ec.WorkflowID, ec.CorrelationID, ec.TenantID).
					WithWorkflowNode(currentNode.ID, currentNode.Type, currentNode.Label, durationMs, privacy.LogData(nodeData)).
					Build(),
			).
			Info("workflow node completed")

		nodeSpan.End()

		// After a provider node completes, async-write to cache if there was a cache miss
		if ec.Test == nil && (currentNode.Type == "provider" || currentNode.Type == "agent") && ec.CacheMiss && ec.Response != nil {
			e.asyncCacheWrite(ctx, ec)
			ec.CacheMiss = false // Prevent duplicate writes
		}

		// Response node is terminal
		if currentNode.Type == "response" || (ec.Test != nil && ec.Test.StopAfter == currentNode.ID) {
			break
		}

		// Resolve next node based on the result handle
		nextNode := graph.ResolveNextNode(currentNode.ID, result.NextHandle)
		if nextNode == nil {
			if ec.Test != nil {
				return fmt.Errorf("node %q has no connection for %q", currentNode.ID, result.NextHandle)
			}
			// No outgoing edge for this handle -- end of path
			logger.WithFields(
				"node_id", currentNode.ID,
				"handle", result.NextHandle,
			).Debug("no next node found, ending execution")
			break
		}

		currentNode = nextNode
	}

	if target != nil && !visited[ec.Test.StopAfter] {
		return fmt.Errorf("path ended before test target %q", ec.Test.StopAfter)
	}
	// Extract response content for the done event and fallback chunk emission.
	var responseContent string
	if ec.Response != nil && len(ec.Response.Choices) > 0 {
		msg := ec.Response.Choices[0].Message
		if len(msg.Content) > 0 && msg.Content[0].Text != nil {
			responseContent = *msg.Content[0].Text
		}
	}

	// If streaming was not used (non-streaming path), the response content was
	// never sent as chunk events. Emit it now so the frontend always receives it.
	if !ec.StreamingEnabled && responseContent != "" {
		emitEvent(ExecutionEvent{
			Type:         "chunk",
			ChunkContent: responseContent,
		})
	}

	// Emit done event
	totalDuration := time.Since(ec.StartTime).Milliseconds()
	doneData := map[string]string{
		"total_duration_ms": fmt.Sprintf("%d", totalDuration),
	}
	if ec.Test != nil {
		doneData["test"] = "true"
		doneData["state_writes_discarded"] = fmt.Sprint(len(ec.PendingStateWrites))
		doneData["stop_after"] = ec.Test.StopAfter
	}
	if ec.RecoveredError {
		doneData["recovered"] = "true"
	}
	WriteUsage(doneData, ec.Usage().Calls())
	// Always include response content in done data as a fallback for the frontend.
	if responseContent != "" {
		doneData["response_content"] = responseContent
	}

	emitEvent(ExecutionEvent{
		Type:       "done",
		Data:       doneData,
		DurationMs: totalDuration,
	})

	logger.WithCategory(logger.CategoryOperational).WithContext(ctx).
		WithLogEvent(logger.EventWorkflowExecutionDone).
		WithPayload(
			logger.NewPayload().
				WithWorkflowExecution(ec.ExecutionID, ec.WorkflowID, ec.CorrelationID, ec.TenantID).
				Build(),
		).
		Info("workflow execution done")

	return nil
}

// asyncCacheWrite stores the provider response in the cache after a cache miss.
// It runs asynchronously so the workflow execution is not blocked.
func (e *Engine) asyncCacheWrite(ctx context.Context, ec *ExecutionContext) {
	fpEngine := fastpath.GetGlobalEngine()
	if fpEngine == nil || !fpEngine.IsEnabled() {
		return
	}

	respBytes, err := json.Marshal(ec.Response)
	if err != nil {
		logger.WithFields("error", err.Error()).Warn("engine: failed to marshal response for cache write")
		return
	}

	cached := &cache.CachedResponse{
		Response:     respBytes,
		CreatedAt:    time.Now(),
		Model:        ec.Response.Model,
		InputTokens:  ec.Response.Usage.PromptTokens,
		OutputTokens: ec.Response.Usage.CompletionTokens,
	}

	cacheType := ec.CacheType
	cacheQuery := ec.CacheQuery
	if ec.CacheKey == nil {
		return
	}
	// Write under the request the cache node looked up, not the current
	// ec.Messages (the provider node has since injected context and appended
	// its reply, which would produce a key no lookup ever computes).
	req := NewCacheRequest(*ec.CacheKey)

	go func() {
		// Detach from cancellation so the write completes even if the request
		// ctx is cancelled, but keep its values: cache entries are owned by the
		// authenticated tenant in ctx, and a tenantless ctx stores nothing.
		writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()

		switch cacheType {
		case "exact":
			fpEngine.CacheResponseWithContext(writeCtx, req, cached)
			logger.Debug("engine: async exact cache write completed")
		case "semantic":
			if cacheQuery != "" {
				fpEngine.CacheSemanticResponseWithContext(writeCtx, req, cacheQuery, cached)
				logger.Debug("engine: async semantic cache write completed")
			}
		}
	}()
}

// CacheKeyRequest is the normalized request a workflow's response-cache entry
// is keyed on. It copies messages so later in-place edits of ec.Messages by
// downstream nodes cannot change a snapshot.
func CacheKeyRequest(model string, messages []gw.Message, sampling gw.SamplingParams) gw.ChatCompletionRequest {
	return gw.ChatCompletionRequest{
		Model:    model,
		Messages: append([]gw.Message(nil), messages...),
		Sampling: sampling,
	}
}

// CacheRequest adapts a workflow cache key request to cache.ChatRequest,
// fingerprinting it at most once.
type CacheRequest struct {
	req  gw.ChatCompletionRequest
	memo cache.FingerprintMemo
}

// NewCacheRequest wraps a request produced by CacheKeyRequest.
func NewCacheRequest(req gw.ChatCompletionRequest) *CacheRequest {
	return &CacheRequest{req: req}
}

func (r *CacheRequest) GetModel() string        { return r.req.Model }
func (r *CacheRequest) GetTemperature() float64 { return r.req.Sampling.Temperature }
func (r *CacheRequest) GetMaxTokens() int       { return r.req.Sampling.MaxTokens }
func (r *CacheRequest) GetTopP() float64        { return r.req.Sampling.TopP }
func (r *CacheRequest) GetStream() bool         { return false }
func (r *CacheRequest) CacheFingerprint() []byte {
	return r.memo.Exact(func() []byte { return gw.ChatCacheFingerprint(r.req) })
}
func (r *CacheRequest) SemanticContextFingerprint() []byte {
	return r.memo.Semantic(func() []byte { return gw.ChatSemanticContextFingerprint(r.req) })
}

func (r *CacheRequest) GetMessages() []cache.Message {
	msgs := make([]cache.Message, 0, len(r.req.Messages))
	for i := range r.req.Messages {
		msgs = append(msgs, &engineMessageAdapter{msg: &r.req.Messages[i]})
	}
	return msgs
}

// engineMessageAdapter implements cache.Message by wrapping a gw.Message.
type engineMessageAdapter struct {
	msg *gw.Message
}

func (m *engineMessageAdapter) GetRole() string { return string(m.msg.Role) }

func (m *engineMessageAdapter) GetContent() string {
	if len(m.msg.Content) > 0 && m.msg.Content[0].Text != nil {
		return *m.msg.Content[0].Text
	}
	return ""
}

// copyMap returns a shallow copy of a string map to avoid aliasing.
func copyMap(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	c := make(map[string]string, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}
