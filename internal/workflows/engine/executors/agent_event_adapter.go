package executors

import (
	"fmt"
	"time"

	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// AgentEventSinkAdapter bridges the agent runtime EventSink interface to the
// workflow engine's ExecutionEvent callback. It translates agent loop lifecycle
// events (llm.chunk, tool_call.start, etc.) into ExecutionEvent values that
// the workflow streaming infrastructure understands.
//
// Implements agentrt.EventSink.
type AgentEventSinkAdapter struct {
	nodeID    string
	nodeType  string
	nodeLabel string
	onEvent   func(engine.ExecutionEvent) error
}

// Compile-time interface check.
var _ agentrt.EventSink = (*AgentEventSinkAdapter)(nil)

// OnEvent maps an agent runtime Event to a workflow ExecutionEvent and
// forwards it via the onEvent callback.
func (a *AgentEventSinkAdapter) OnEvent(evt agentrt.Event) error {
	if a.onEvent == nil {
		return nil
	}

	we := a.mapEvent(evt)
	return a.onEvent(we)
}

// mapEvent converts a single agent runtime Event into a workflow ExecutionEvent.
func (a *AgentEventSinkAdapter) mapEvent(evt agentrt.Event) engine.ExecutionEvent {
	base := engine.ExecutionEvent{
		NodeID:    a.nodeID,
		NodeType:  a.nodeType,
		NodeLabel: a.nodeLabel,
		Timestamp: evt.Timestamp,
	}

	switch evt.Type {
	// ----------------------------------------------------------------
	// LLM streaming chunk -> workflow "chunk"
	// ----------------------------------------------------------------
	case agentrt.EventLLMChunk:
		base.Type = "chunk"
		base.ChunkContent = evt.TextDelta

	// ----------------------------------------------------------------
	// Tool call lifecycle
	// ----------------------------------------------------------------
	case agentrt.EventToolCallStart:
		base.Type = "agent.tool_call.start"
		base.Data = map[string]string{
			"tool_call_id": evt.ToolCallID,
			"tool_name":    evt.ToolName,
			"tool_args":    evt.ToolArgs,
		}

	case agentrt.EventToolCallEnd:
		base.Type = "agent.tool_call.end"
		base.Data = map[string]string{
			"tool_call_id": evt.ToolCallID,
			"tool_name":    evt.ToolName,
			"tool_result":  truncateEventString(evt.ToolResult, 4000),
			"tool_success": fmt.Sprintf("%v", evt.ToolSuccess),
			"duration_ms":  fmt.Sprintf("%d", evt.ToolDuration),
		}
		base.DurationMs = evt.ToolDuration

	case agentrt.EventToolCallError:
		base.Type = "agent.tool_call.error"
		base.Error = evt.Error
		base.Data = map[string]string{
			"tool_call_id": evt.ToolCallID,
			"tool_name":    evt.ToolName,
			"tool_result":  truncateEventString(evt.ToolResult, 4000),
			"duration_ms":  fmt.Sprintf("%d", evt.ToolDuration),
		}
		base.DurationMs = evt.ToolDuration

	// ----------------------------------------------------------------
	// Turn lifecycle
	// ----------------------------------------------------------------
	case agentrt.EventTurnStart:
		base.Type = "agent.turn.start"
		base.Data = buildStringData(evt.Data)

	case agentrt.EventTurnEnd:
		base.Type = "agent.turn.end"
		base.Data = buildStringData(evt.Data)
		if evt.Usage != nil {
			mergeUsageData(base.Data, evt.Usage)
		}

	// ----------------------------------------------------------------
	// LLM call boundaries (informational)
	// ----------------------------------------------------------------
	case agentrt.EventLLMStart:
		base.Type = "agent.llm.start"
		base.Data = buildStringData(evt.Data)

	case agentrt.EventLLMEnd:
		base.Type = "agent.llm.end"
		base.Data = buildStringData(evt.Data)
		if evt.Usage != nil {
			mergeUsageData(base.Data, evt.Usage)
		}
		if evt.Error != "" {
			base.Error = evt.Error
		}

	// ----------------------------------------------------------------
	// HITL approval
	// ----------------------------------------------------------------
	case agentrt.EventApprovalRequested:
		base.Type = "agent.approval.requested"
		base.Data = buildStringData(evt.Data)
		if evt.ReviewID != "" {
			if base.Data == nil {
				base.Data = make(map[string]string)
			}
			base.Data["review_id"] = evt.ReviewID
		}

	case agentrt.EventApprovalResolved:
		base.Type = "agent.approval.resolved"
		base.Data = buildStringData(evt.Data)
		if evt.ReviewID != "" {
			if base.Data == nil {
				base.Data = make(map[string]string)
			}
			base.Data["review_id"] = evt.ReviewID
		}

	case agentrt.EventApprovalHeartbeat:
		base.Type = "agent.approval.heartbeat"
		if evt.ReviewID != "" {
			base.Data = map[string]string{"review_id": evt.ReviewID}
		}

	case agentrt.EventApprovalCancelled:
		base.Type = "agent.approval.cancelled"
		base.Data = map[string]string{
			"review_id": evt.ReviewID,
			"reason":    evt.Reason,
		}

	// ----------------------------------------------------------------
	// Termination / session errors
	// ----------------------------------------------------------------
	case agentrt.EventTermination:
		base.Type = "agent.termination"
		base.Data = map[string]string{"reason": evt.Reason}

	case agentrt.EventSessionError:
		base.Type = "agent.error"
		base.Error = evt.Error

	case agentrt.EventSteerReceived:
		base.Type = "agent.steer.received"
		base.Data = buildStringData(evt.Data)

	case agentrt.EventCheckpoint:
		base.Type = "agent.checkpoint"
		base.Data = buildStringData(evt.Data)

	case agentrt.EventSessionStart:
		base.Type = "agent.session.start"
		base.Data = buildStringData(evt.Data)

	case agentrt.EventSessionEnd:
		base.Type = "agent.session.end"
		base.Data = buildStringData(evt.Data)

	// ----------------------------------------------------------------
	// Fallback: unknown event types get a generic mapping
	// ----------------------------------------------------------------
	default:
		base.Type = fmt.Sprintf("agent.%s", evt.Type)
		base.Data = buildStringData(evt.Data)
		if evt.Error != "" {
			base.Error = evt.Error
		}
	}

	// Ensure timestamp is set
	if base.Timestamp.IsZero() {
		base.Timestamp = time.Now()
	}

	return base
}

// ---------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------

// buildStringData converts a map[string]interface{} to map[string]string,
// formatting non-string values with fmt.Sprintf.
func buildStringData(src map[string]interface{}) map[string]string {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		switch tv := v.(type) {
		case string:
			out[k] = tv
		default:
			out[k] = fmt.Sprintf("%v", v)
		}
	}
	return out
}

// mergeUsageData adds token usage fields into an existing string data map.
func mergeUsageData(data map[string]string, usage *agentrt.UsageDelta) {
	if data == nil || usage == nil {
		return
	}
	data["prompt_tokens"] = fmt.Sprintf("%d", usage.PromptTokens)
	data["completion_tokens"] = fmt.Sprintf("%d", usage.CompletionTokens)
	data["total_tokens"] = fmt.Sprintf("%d", usage.TotalTokens)
}

// truncateEventString truncates a string to maxLen for inclusion in event data.
func truncateEventString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
