package agents

import (
	"encoding/json"
	"io"
	"strings"

	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// Stream event types the runner acts on. The runtime emits many more; the
// rest are passed through in --json mode and ignored otherwise.
const (
	evSessionStart       = "session.start"
	evSessionEnd         = "session.end"
	evSessionError       = "session.error"
	evTurnStart          = "turn.start"
	evTurnEnd            = "turn.end"
	evLLMStart           = "llm.start"
	evLLMChunk           = "llm.chunk"
	evLLMEnd             = "llm.end"
	evToolCallStart      = "tool_call.start"
	evToolCallEnd        = "tool_call.end"
	evToolCallError      = "tool_call.error"
	evTermination        = "termination"
	evApprovalRequested  = "approval.requested"
	evApprovalResolved   = "approval.resolved"
	evApprovalCancelled  = "approval.cancelled"
	evUserInputRequested = "user_input.requested"
	evUserInputReceived  = "user_input.received"
	evUserInputCancelled = "user_input.cancelled"
	evSpawnStart         = "spawn.start"
	evSpawnEnd           = "spawn.end"
	evSpawnError         = "spawn.error"
	evSandboxCreate      = "sandbox.create"
	evSandboxReady       = "sandbox.ready"
	evSandboxError       = "sandbox.error"
	evFallbackTriggered  = "fallback.triggered"
	evFallbackSucceeded  = "fallback.succeeded"
	evFallbackFailed     = "fallback.failed"
	evCompactionApplied  = "compaction.applied"
)

// Tools the runner presents specially.
const (
	toolAskUser       = "ask_user"
	toolSpawnAgent    = "spawn_agent"
	toolParallelTasks = "parallel_tasks"
)

// isChildEvent reports whether ev came from a sub-agent. Child loops run
// under their own session id (spawn_* or parallel_*) and their events are
// forwarded on the parent stream; the session id is the only marker of that
// which survives the stream.
func isChildEvent(ev *agentsv1.AgentEvent, rootSessionID string) bool {
	id := ev.GetSessionId()
	return id != "" && rootSessionID != "" && id != rootSessionID
}

// jsonEvent is the --json wire format: one object per line, with the same
// snake_case names the AgentEvent proto uses. Zero values are omitted, except
// tool_success, which is always present on tool results.
type jsonEvent struct {
	Type       string `json:"type"`
	SessionID  string `json:"session_id,omitempty"`
	TurnNumber int32  `json:"turn_number,omitempty"`

	TextDelta string `json:"text_delta,omitempty"`

	ToolCallID     string `json:"tool_call_id,omitempty"`
	ToolName       string `json:"tool_name,omitempty"`
	ToolArgs       string `json:"tool_args,omitempty"`
	ToolResult     string `json:"tool_result,omitempty"`
	ToolSuccess    *bool  `json:"tool_success,omitempty"`
	ToolDurationMs int64  `json:"tool_duration_ms,omitempty"`

	FinishReason string `json:"finish_reason,omitempty"`
	Error        string `json:"error,omitempty"`

	PromptTokens     int32 `json:"prompt_tokens,omitempty"`
	CompletionTokens int32 `json:"completion_tokens,omitempty"`
	TotalTokens      int32 `json:"total_tokens,omitempty"`
	CacheReadTokens  int32 `json:"cache_read_tokens,omitempty"`
	CacheWriteTokens int32 `json:"cache_write_tokens,omitempty"`

	ReviewID         string            `json:"review_id,omitempty"`
	PendingToolCalls []jsonPendingTool `json:"pending_tool_calls,omitempty"`
	ApprovalAction   string            `json:"approval_action,omitempty"`
	UserInputID      string            `json:"user_input_id,omitempty"`

	SandboxID         string `json:"sandbox_id,omitempty"`
	SandboxExitCode   int32  `json:"sandbox_exit_code,omitempty"`
	SandboxDurationMs int64  `json:"sandbox_duration_ms,omitempty"`

	FallbackFromModel string `json:"fallback_from_model,omitempty"`
	FallbackToModel   string `json:"fallback_to_model,omitempty"`
	FallbackAttempt   int32  `json:"fallback_attempt,omitempty"`
}

type jsonPendingTool struct {
	ToolCallID string `json:"tool_call_id"`
	ToolName   string `json:"tool_name"`
	ToolArgs   string `json:"tool_args,omitempty"`
}

func toJSONEvent(ev *agentsv1.AgentEvent) jsonEvent {
	out := jsonEvent{
		Type:              ev.GetType(),
		SessionID:         ev.GetSessionId(),
		TurnNumber:        ev.GetTurnNumber(),
		TextDelta:         ev.GetTextDelta(),
		ToolCallID:        ev.GetToolCallId(),
		ToolName:          ev.GetToolName(),
		ToolArgs:          ev.GetToolArgs(),
		ToolResult:        ev.GetToolResult(),
		ToolDurationMs:    ev.GetToolDurationMs(),
		FinishReason:      ev.GetFinishReason(),
		Error:             ev.GetError(),
		PromptTokens:      ev.GetPromptTokens(),
		CompletionTokens:  ev.GetCompletionTokens(),
		TotalTokens:       ev.GetTotalTokens(),
		CacheReadTokens:   ev.GetCacheReadTokens(),
		CacheWriteTokens:  ev.GetCacheWriteTokens(),
		ReviewID:          ev.GetReviewId(),
		ApprovalAction:    ev.GetApprovalAction(),
		UserInputID:       ev.GetUserInputId(),
		SandboxID:         ev.GetSandboxId(),
		SandboxExitCode:   ev.GetSandboxExitCode(),
		SandboxDurationMs: ev.GetSandboxDurationMs(),
		FallbackFromModel: ev.GetFallbackFromModel(),
		FallbackToModel:   ev.GetFallbackToModel(),
		FallbackAttempt:   ev.GetFallbackAttempt(),
	}
	if t := ev.GetType(); t == evToolCallEnd || t == evToolCallError {
		ok := ev.GetToolSuccess()
		out.ToolSuccess = &ok
	}
	for _, tc := range ev.GetPendingToolCalls() {
		out.PendingToolCalls = append(out.PendingToolCalls, jsonPendingTool{
			ToolCallID: tc.GetToolCallId(),
			ToolName:   tc.GetToolName(),
			ToolArgs:   tc.GetToolArgs(),
		})
	}
	return out
}

// jsonRenderer writes every stream event as one JSON object per line.
// Nothing else goes to its writer, so the output is safe to pipe into jq.
type jsonRenderer struct {
	enc *json.Encoder
}

func newJSONRenderer(w io.Writer) *jsonRenderer {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return &jsonRenderer{enc: enc}
}

func (j *jsonRenderer) Event(ev *agentsv1.AgentEvent) {
	_ = j.enc.Encode(toJSONEvent(ev))
}

// The remaining renderer methods are no-ops: in --json mode the stream is the
// whole output, and anything the CLI itself has to say goes to stderr as an
// error from the command.
func (j *jsonRenderer) Header(sessionHeader)     {}
func (j *jsonRenderer) Notice(string)            {}
func (j *jsonRenderer) Warn(string)              {}
func (j *jsonRenderer) Error(string)             {}
func (j *jsonRenderer) FallbackText(string)      {}
func (j *jsonRenderer) BeginTurn()               {}
func (j *jsonRenderer) EndTurn(turnOutcome)      {}
func (j *jsonRenderer) Approval(approvalRequest) {}
func (j *jsonRenderer) Question(userQuestion)    {}
func (j *jsonRenderer) Quiet()                   {}
func (j *jsonRenderer) Spacer()                  {}

// parseToolArgs decodes a tool call's JSON arguments. Arguments that are not
// a JSON object come back as nil.
func parseToolArgs(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}
