package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/everstacklabs/everstack/internal/functions/toolloop"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/retrypolicy"
	"github.com/everstacklabs/everstack/internal/telemetry"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	"go.opentelemetry.io/otel/trace"
)

// LoopConfig controls the agent loop behavior.
type LoopConfig struct {
	MaxIterations       int32         // Max LLM->tool cycles per user message (default: 25)
	MaxToolCallsPerTurn int32         // Max tool calls across all iterations (default: 10)
	MaxHistoryMessages  int32         // Max conversation messages to include in LLM context (0 = unlimited, default: 100)
	EnableStreaming      bool          // Stream text deltas to EventSink (default: true)
	TurnTimeout         time.Duration // Per-turn timeout including all iterations (default: 5m)
	SessionTokenBudget  int64         // Maximum total tokens per session (0 = unlimited)
}

const maxToolArgSize = 64 * 1024 // 64KB per tool argument

// DefaultLoopConfig returns sensible defaults.
func DefaultLoopConfig() LoopConfig {
	return LoopConfig{
		MaxIterations:       25,
		MaxToolCallsPerTurn: 10,
		MaxHistoryMessages:  100,
		EnableStreaming:      true,
		TurnTimeout:         5 * time.Minute,
	}
}

// ToolResultMeta stores tool call result metadata for persistence.
type ToolResultMeta struct {
	Result     string `json:"result"`
	Success    bool   `json:"success"`
	DurationMs int64  `json:"duration_ms"`
}

// LoopState tracks the state of the agent loop across iterations.
type LoopState struct {
	Messages          []gw.Message // Full conversation including tool results
	TurnNumber        int32
	IterationCount    int32 // Iterations within current turn
	TotalToolCalls    int32
	CumulativeUsage   UsageDelta
	FinishReason      string
	LastAssistantText string
	Done              bool
	ToolResults       map[string]ToolResultMeta // Tool call results keyed by tool_call_id (reset per turn)
}

// SteerMessage allows injecting messages between loop iterations.
type SteerMessage struct {
	Role    string `json:"role"`    // "user" or "system"
	Content string `json:"content"`
}

// LoopInput contains everything needed for a loop run.
type LoopInput struct {
	TenantID     string
	AgentID      string
	SessionID    string
	Model        string
	SystemPrompt string
	Tools        []string
	Sampling     gw.SamplingParams
	UserInput    string
	SteerCh      <-chan SteerMessage // For message injection between iterations

	// HITL approval gate (nil = disabled)
	HITLConfig *HITLConfig
	ApprovalCh chan<- ApprovalRequest  // loop sends requests to SessionManager
	DecisionCh <-chan ApprovalDecision // loop receives decisions from SessionManager

	// Model fallback configuration (nil = disabled)
	FallbackConfig *FallbackConfig
	// API type: "chat_completions" or "responses"
	APIType string

	// Synthetic tool interceptor (nil = no synthetic tools)
	Interceptor interface {
		IsSyntheticTool(name string) bool
		ExecuteSyntheticTool(ctx context.Context, name string, argsJSON string) (string, error)
	}
}

// Loop orchestrates the agentic loop: LLM call -> detect tool calls -> execute tools -> repeat.
type Loop struct {
	engine   *Engine
	toolLoop *toolloop.LoopManager
	emitter  *Emitter
	config   LoopConfig
}

// NewLoop creates a new agent loop.
func NewLoop(engine *Engine, toolLoop *toolloop.LoopManager, emitter *Emitter, config LoopConfig) *Loop {
	if config.MaxIterations <= 0 {
		config.MaxIterations = 25
	}
	if config.MaxToolCallsPerTurn <= 0 {
		config.MaxToolCallsPerTurn = 10
	}
	if config.MaxHistoryMessages <= 0 {
		config.MaxHistoryMessages = 100
	}
	if config.TurnTimeout <= 0 {
		config.TurnTimeout = 5 * time.Minute
	}
	return &Loop{
		engine:   engine,
		toolLoop: toolLoop,
		emitter:  emitter,
		config:   config,
	}
}

// Run executes the complete agentic loop for one user message.
// It iterates: LLM call -> check for tool calls -> execute tools -> append results -> repeat
// until the LLM produces a final response or a termination condition is hit.
func (l *Loop) Run(ctx context.Context, state *LoopState, input *LoopInput) (*LoopState, error) {
	// Apply turn timeout
	turnCtx, cancel := context.WithTimeout(ctx, l.config.TurnTimeout)
	defer cancel()

	// Resolve provider ONCE for all iterations
	chatProvider, _, err := l.engine.ResolveProvider(turnCtx, input.Model)
	if err != nil {
		l.emitter.Emit(Event{
			Type:      EventSessionError,
			SessionID: input.SessionID,
			Timestamp: time.Now(),
			Error:     err.Error(),
		})
		return state, err
	}

	// Build tool definitions ONCE from DB.
	// If an interceptor is attached, use its BuildToolDefinitions which
	// includes both regular DB-backed tools and synthetic tools.
	var toolDefs []gw.ToolDefinition
	type toolDefBuilder interface {
		BuildToolDefinitions(ctx context.Context, tenantID string, functionNames []string) ([]gw.ToolDefinition, error)
	}
	if input.Interceptor != nil {
		if builder, ok := input.Interceptor.(toolDefBuilder); ok {
			toolDefs, err = builder.BuildToolDefinitions(turnCtx, input.TenantID, input.Tools)
			if err != nil {
				logger.WithFields(
					"agent_id", input.AgentID,
					"session_id", input.SessionID,
					"error", err.Error(),
				).Warn("failed to build tool definitions via interceptor, continuing without tools")
			}
		}
	}
	if len(toolDefs) == 0 && l.toolLoop != nil && l.toolLoop.IsEnabled() && len(input.Tools) > 0 {
		toolDefs, err = l.toolLoop.BuildToolDefinitions(turnCtx, input.TenantID, input.Tools)
		if err != nil {
			logger.WithFields(
				"agent_id", input.AgentID,
				"session_id", input.SessionID,
				"error", err.Error(),
			).Warn("failed to build tool definitions, continuing without tools")
		}
	}
	hasTools := len(toolDefs) > 0

	// Append system prompt if not already present
	if input.SystemPrompt != "" && len(state.Messages) == 0 {
		state.Messages = append(state.Messages, gw.Message{
			Role:    gw.RoleSystem,
			Content: []gw.ContentPart{{Type: "text", Text: strPtr(input.SystemPrompt)}},
		})
	}

	// Append current user input
	state.Messages = append(state.Messages, gw.Message{
		Role:    gw.RoleUser,
		Content: []gw.ContentPart{{Type: "text", Text: strPtr(input.UserInput)}},
	})

	state.TurnNumber++
	state.IterationCount = 0
	state.ToolResults = nil // Reset per turn; populated during tool execution

	// Start OTEL turn span
	turnCtxSpan, turnSpan := telemetry.StartAgentTurnSpan(turnCtx, input.SessionID, int(state.TurnNumber))
	defer func() {
		attrs.SetAgentTurnMetrics(turnSpan,
			int(state.IterationCount),
			int(state.TotalToolCalls),
			int64(state.CumulativeUsage.PromptTokens),
			int64(state.CumulativeUsage.CompletionTokens),
			int64(state.CumulativeUsage.TotalTokens),
			0,
		)
		turnSpan.End()
	}()
	// Replace turnCtx with span context so child spans are nested under the turn
	turnCtx = turnCtxSpan

	l.emitter.Emit(Event{
		Type:       EventTurnStart,
		SessionID:  input.SessionID,
		TurnNumber: state.TurnNumber,
		Timestamp:  time.Now(),
	})

	// Iteration loop
	for {
		// Check context cancellation
		if err := turnCtx.Err(); err != nil {
			state.FinishReason = "timeout"
			state.Done = true
			l.emitter.Emit(Event{
				Type:       EventTermination,
				SessionID:  input.SessionID,
				TurnNumber: state.TurnNumber,
				Timestamp:  time.Now(),
				Reason:     "timeout",
			})
			break
		}

		// Check max iterations
		if state.IterationCount >= l.config.MaxIterations {
			state.FinishReason = "max_iterations"
			state.Done = true
			l.emitter.Emit(Event{
				Type:       EventTermination,
				SessionID:  input.SessionID,
				TurnNumber: state.TurnNumber,
				Timestamp:  time.Now(),
				Reason:     "max_iterations",
			})
			break
		}

		// Check max tool calls
		if state.TotalToolCalls >= l.config.MaxToolCallsPerTurn {
			state.FinishReason = "max_tool_calls"
			state.Done = true
			l.emitter.Emit(Event{
				Type:       EventTermination,
				SessionID:  input.SessionID,
				TurnNumber: state.TurnNumber,
				Timestamp:  time.Now(),
				Reason:     "max_tool_calls",
			})
			break
		}

		// Check session-level token budget
		if l.config.SessionTokenBudget > 0 && int64(state.CumulativeUsage.TotalTokens) >= l.config.SessionTokenBudget {
			state.FinishReason = "token_budget_exhausted"
			state.Done = true
			l.emitter.Emit(Event{
				Type:       EventTermination,
				SessionID:  input.SessionID,
				TurnNumber: state.TurnNumber,
				Timestamp:  time.Now(),
				Reason:     "token_budget_exhausted",
			})
			break
		}

		state.IterationCount++

		// Truncate conversation history to fit within the configured limit.
		// Always preserves the system prompt (first message) and the most recent
		// messages to stay within LLM context window limits.
		messagesToSend := state.Messages
		if l.config.MaxHistoryMessages > 0 && int32(len(messagesToSend)) > l.config.MaxHistoryMessages {
			// Keep system prompt (index 0) + the most recent (limit-1) messages
			tail := messagesToSend[int32(len(messagesToSend))-l.config.MaxHistoryMessages+1:]
			if len(messagesToSend) > 0 && messagesToSend[0].Role == gw.RoleSystem {
				truncated := make([]gw.Message, 0, l.config.MaxHistoryMessages)
				truncated = append(truncated, messagesToSend[0])
				truncated = append(truncated, tail...)
				messagesToSend = truncated
			} else {
				messagesToSend = tail
			}
		}

		// Build request
		req := l.engine.BuildChatRequest(input.Model, messagesToSend, toolDefs, input.Sampling)

		l.emitter.Emit(Event{
			Type:       EventLLMStart,
			SessionID:  input.SessionID,
			TurnNumber: state.TurnNumber,
			Timestamp:  time.Now(),
			Data: map[string]interface{}{
				"iteration":     state.IterationCount,
				"message_count": len(state.Messages),
			},
		})

		// Execute LLM call (with optional fallback)
		llmStart := time.Now()
		var resp *gw.ChatCompletionResponse

		onChunk := func(textDelta string) error {
			l.emitter.Emit(Event{
				Type:       EventLLMChunk,
				SessionID:  input.SessionID,
				TurnNumber: state.TurnNumber,
				Timestamp:  time.Now(),
				TextDelta:  textDelta,
			})
			return nil
		}

		var usedProvider gw.ChatProvider
		resp, usedProvider, err = l.callWithFallback(turnCtx, chatProvider, input.Model, req, input, state, onChunk)
		if usedProvider != nil {
			chatProvider = usedProvider
		}

		llmDuration := time.Since(llmStart).Milliseconds()

		if err != nil {
			l.emitter.Emit(Event{
				Type:       EventLLMEnd,
				SessionID:  input.SessionID,
				TurnNumber: state.TurnNumber,
				Timestamp:  time.Now(),
				Error:      err.Error(),
			})
			state.FinishReason = "error"
			state.Done = true
			return state, fmt.Errorf("LLM call failed: %w", err)
		}

		// Accumulate usage
		state.CumulativeUsage.PromptTokens += resp.Usage.PromptTokens
		state.CumulativeUsage.CompletionTokens += resp.Usage.CompletionTokens
		state.CumulativeUsage.TotalTokens += resp.Usage.TotalTokens

		l.emitter.Emit(Event{
			Type:       EventLLMEnd,
			SessionID:  input.SessionID,
			TurnNumber: state.TurnNumber,
			Timestamp:  time.Now(),
			Usage: &UsageDelta{
				PromptTokens:     resp.Usage.PromptTokens,
				CompletionTokens: resp.Usage.CompletionTokens,
				TotalTokens:      resp.Usage.TotalTokens,
			},
			Data: map[string]interface{}{
				"latency_ms": llmDuration,
			},
		})

		// Check if tool execution is needed.
		// Enter the tool loop when:
		// 1. Regular tools are configured and toolLoop indicates tool calls, OR
		// 2. Synthetic tools exist (via interceptor) and response has tool calls
		// Without this guard, a model that returns finish_reason "tool_calls"
		// (e.g. via streaming artefacts) will spin for max_iterations doing nothing.
		hasRegularTools := l.toolLoop != nil && l.toolLoop.IsEnabled()
		regularToolsNeeded := hasRegularTools && l.toolLoop.ShouldExecuteToolLoop(resp)
		responseHasToolCalls := len(resp.Choices) > 0 && len(resp.Choices[0].Message.ToolCalls) > 0
		syntheticToolsNeeded := input.Interceptor != nil && responseHasToolCalls

		shouldLoop := hasTools && (regularToolsNeeded || syntheticToolsNeeded)

		if !shouldLoop {
			// Extract final assistant text
			if len(resp.Choices) > 0 {
				state.FinishReason = resp.Choices[0].FinishReason
				for _, part := range resp.Choices[0].Message.Content {
					if part.Text != nil {
						state.LastAssistantText = *part.Text
						break
					}
				}
				// Append assistant message to history
				state.Messages = append(state.Messages, resp.Choices[0].Message)
			}
			state.Done = true
			break
		}

		// Tool execution phase - extract tool calls from response
		var toolCalls []toolloop.ToolCallMessage
		if l.toolLoop != nil {
			toolCalls = l.toolLoop.ExtractToolCalls(resp)
		} else if len(resp.Choices) > 0 && len(resp.Choices[0].Message.ToolCalls) > 0 {
			// Fallback for synthetic-only tools: extract directly from response
			for _, tc := range resp.Choices[0].Message.ToolCalls {
				toolCalls = append(toolCalls, toolloop.ToolCallMessage{
					ID:   tc.ID,
					Type: tc.Type,
					Function: toolloop.ToolCallFunction{
						Name:      tc.Function.Name,
						Arguments: tc.Function.Arguments,
					},
				})
			}
		}

		// Defensive guard: if finish_reason indicated tool calls but none could
		// be extracted (e.g. streaming parser did not assemble ToolCalls), treat
		// the response as a final text reply to avoid an infinite empty loop.
		if len(toolCalls) == 0 {
			logger.WithFields(
				"session_id", input.SessionID,
				"iteration", state.IterationCount,
				"finish_reason", resp.Choices[0].FinishReason,
			).Warn("tool loop: finish_reason indicates tool_calls but none could be extracted, breaking")

			if len(resp.Choices) > 0 {
				state.FinishReason = resp.Choices[0].FinishReason
				for _, part := range resp.Choices[0].Message.Content {
					if part.Text != nil {
						state.LastAssistantText = *part.Text
						break
					}
				}
				state.Messages = append(state.Messages, resp.Choices[0].Message)
			}
			state.Done = true
			break
		}

		state.TotalToolCalls += int32(len(toolCalls))

		// Validate tool argument sizes
		for i, tc := range toolCalls {
			if len(tc.Function.Arguments) > maxToolArgSize {
				logger.WithFields(
					"session_id", input.SessionID,
					"tool_name", tc.Function.Name,
					"arg_size", len(tc.Function.Arguments),
				).Warn("tool argument exceeds size limit, truncating")
				// Replace with error result instead of executing
				errText := fmt.Sprintf("Tool call rejected: arguments exceed maximum size of %d bytes", maxToolArgSize)
				state.Messages = append(state.Messages, resp.Choices[0].Message)
				state.Messages = append(state.Messages, gw.Message{
					Role:       gw.RoleTool,
					ToolCallID: tc.ID,
					Content:    []gw.ContentPart{{Type: "text", Text: strPtr(errText)}},
				})
				// Remove the oversized tool call so it doesn't get executed
				toolCalls = append(toolCalls[:i], toolCalls[i+1:]...)
				if len(toolCalls) == 0 {
					continue
				}
			}
		}

		// ================================================================
		// HITL Approval Gate: check if any tool calls need human approval
		// ================================================================
		if input.HITLConfig != nil && input.ApprovalCh != nil && input.DecisionCh != nil {
			// Convert toolloop.ToolCallMessage to gw.ToolCall for the approval filter.
			gwToolCalls := make([]gw.ToolCall, len(toolCalls))
			for i, tc := range toolCalls {
				gwToolCalls[i] = gw.ToolCall{
					ID:   tc.ID,
					Type: tc.Type,
					Function: gw.ToolCallFunction{
						Name:      tc.Function.Name,
						Arguments: tc.Function.Arguments,
					},
				}
			}
			needsApproval := FilterToolCallsNeedingApproval(gwToolCalls, input.HITLConfig)
			if len(needsApproval) > 0 {
				reviewID := uuid.New().String()
				approvalTimeout := time.Duration(input.HITLConfig.TimeoutSeconds) * time.Second
				expiresAt := time.Now().Add(approvalTimeout)

				// Emit approval.requested event (reaches client via stream)
				l.emitter.Emit(Event{
					Type:       EventApprovalRequested,
					SessionID:  input.SessionID,
					TurnNumber: state.TurnNumber,
					Timestamp:  time.Now(),
					ReviewID:   reviewID,
					Data: map[string]interface{}{
						"tool_calls":      needsApproval,
						"timeout_seconds": input.HITLConfig.TimeoutSeconds,
						"default_action":  input.HITLConfig.DefaultAction,
					},
				})

				// Send to SessionManager for DB persistence (blocking, cancellable)
				select {
				case input.ApprovalCh <- ApprovalRequest{
					ReviewID:   reviewID,
					SessionID:  input.SessionID,
					TenantID:   input.TenantID,
					AgentID:    input.AgentID,
					TurnNumber: state.TurnNumber,
					Iteration:  state.IterationCount,
					ToolCalls:  needsApproval,
					Config:     input.HITLConfig,
					ExpiresAt:  expiresAt,
				}:
				case <-turnCtx.Done():
					state.FinishReason = "cancelled"
					state.Done = true
					return state, turnCtx.Err()
				}

				// Block waiting for human decision, timeout, or cancellation
				approvalTimer := time.NewTimer(approvalTimeout)
				heartbeatTicker := time.NewTicker(15 * time.Second)
				var decision ApprovalDecision
			waitLoop:
				for {
					select {
					case <-turnCtx.Done():
						approvalTimer.Stop()
						heartbeatTicker.Stop()
						l.emitter.Emit(Event{
							Type:       EventApprovalCancelled,
							SessionID:  input.SessionID,
							TurnNumber: state.TurnNumber,
							Timestamp:  time.Now(),
							ReviewID:   reviewID,
							Reason:     "context_cancelled",
						})
						state.FinishReason = "cancelled"
						state.Done = true
						return state, turnCtx.Err()
					case decision = <-input.DecisionCh:
						break waitLoop
					case <-approvalTimer.C:
						decision = ApprovalDecision{
							ReviewID: reviewID,
							Action:   input.HITLConfig.DefaultAction,
							Reason:   "approval_timeout",
						}
						break waitLoop
					case <-heartbeatTicker.C:
						l.emitter.Emit(Event{
							Type:       EventApprovalHeartbeat,
							SessionID:  input.SessionID,
							TurnNumber: state.TurnNumber,
							Timestamp:  time.Now(),
							ReviewID:   reviewID,
						})
					}
				}
				approvalTimer.Stop()
				heartbeatTicker.Stop()

				// Emit approval.resolved event
				l.emitter.Emit(Event{
					Type:       EventApprovalResolved,
					SessionID:  input.SessionID,
					TurnNumber: state.TurnNumber,
					Timestamp:  time.Now(),
					ReviewID:   reviewID,
					Reason:     decision.Action,
					Data: map[string]interface{}{
						"action":      decision.Action,
						"reason":      decision.Reason,
						"resolved_by": decision.ResolvedBy,
					},
				})

				if decision.Action == "deny" {
					// Append the assistant message with tool_calls so the LLM sees them
					state.Messages = append(state.Messages, resp.Choices[0].Message)
					// Append synthetic denial tool results
					for _, tc := range needsApproval {
						denialText := "Tool call denied by human reviewer."
						if decision.Reason != "" {
							denialText += " Reason: " + decision.Reason
						}
						state.Messages = append(state.Messages, gw.Message{
							Role:       gw.RoleTool,
							ToolCallID: tc.ID,
							Content:    []gw.ContentPart{{Type: "text", Text: strPtr(denialText)}},
						})
					}
					continue // skip tool execution, LLM sees denial
				}
				// approved: fall through to existing tool execution
			}
		}

		// Intercept synthetic tool calls (spawn_agent, etc.) before gateway
		var syntheticResults []gw.Message
		var regularToolCalls []toolloop.ToolCallMessage
		if input.Interceptor != nil {
			for _, tc := range toolCalls {
				if input.Interceptor.IsSyntheticTool(tc.Function.Name) {
					l.emitter.Emit(Event{
						Type:       EventToolCallStart,
						SessionID:  input.SessionID,
						TurnNumber: state.TurnNumber,
						Timestamp:  time.Now(),
						ToolCallID: tc.ID,
						ToolName:   tc.Function.Name,
						ToolArgs:   tc.Function.Arguments,
					})
					synthStart := time.Now()
					result, synthErr := input.Interceptor.ExecuteSyntheticTool(turnCtx, tc.Function.Name, tc.Function.Arguments)
					synthDuration := time.Since(synthStart).Milliseconds()
					success := synthErr == nil
					if synthErr != nil {
						result = fmt.Sprintf("Error: %s", synthErr.Error())
					}
					l.emitter.Emit(Event{
						Type:         EventToolCallEnd,
						SessionID:    input.SessionID,
						TurnNumber:   state.TurnNumber,
						Timestamp:    time.Now(),
						ToolCallID:   tc.ID,
						ToolName:     tc.Function.Name,
						ToolResult:   result,
						ToolSuccess:  success,
						ToolDuration: synthDuration,
					})
					// Track result for persistence
					if state.ToolResults == nil {
						state.ToolResults = make(map[string]ToolResultMeta)
					}
					state.ToolResults[tc.ID] = ToolResultMeta{
						Result:     result,
						Success:    success,
						DurationMs: synthDuration,
					}
					syntheticResults = append(syntheticResults, gw.Message{
						Role:       gw.RoleTool,
						ToolCallID: tc.ID,
						Content:    []gw.ContentPart{{Type: "text", Text: strPtr(result)}},
					})
				} else {
					regularToolCalls = append(regularToolCalls, tc)
				}
			}
		} else {
			regularToolCalls = toolCalls
		}

		// Start OTEL spans for each regular tool call and emit start events
		type toolSpanEntry struct {
			span  trace.Span
			start time.Time
		}
		toolSpans := make(map[string]toolSpanEntry, len(regularToolCalls))
		for _, tc := range regularToolCalls {
			_, tcSpan := telemetry.StartAgentToolCallSpan(turnCtx, tc.ID, tc.Function.Name)
			toolSpans[tc.ID] = toolSpanEntry{span: tcSpan, start: time.Now()}

			l.emitter.Emit(Event{
				Type:       EventToolCallStart,
				SessionID:  input.SessionID,
				TurnNumber: state.TurnNumber,
				Timestamp:  time.Now(),
				ToolCallID: tc.ID,
				ToolName:   tc.Function.Name,
				ToolArgs:   tc.Function.Arguments,
			})
		}

		// Execute regular tool calls via the tool loop manager
		var resultMessages []gw.Message
		var toolErr error
		var toolDuration int64
		execCtx := &toolloop.ExecutionContext{
			RequestID:     uuid.New().String(),
			TenantID:      input.TenantID,
			CorrelationID: input.SessionID,
		}

		if len(regularToolCalls) > 0 {
			toolStart := time.Now()
			resultMessages, toolErr = l.toolLoop.ExecuteToolLoop(turnCtx, execCtx, resp)
			toolDuration = time.Since(toolStart).Milliseconds()
		}

		// Merge synthetic results with regular results
		if len(syntheticResults) > 0 {
			// The assistant message with tool_calls must be appended first
			state.Messages = append(state.Messages, resp.Choices[0].Message)
			state.Messages = append(state.Messages, syntheticResults...)
			// Append regular tool results
			state.Messages = append(state.Messages, resultMessages...)
		}

		if toolErr != nil {
			logger.WithFields(
				"session_id", input.SessionID,
				"error", toolErr.Error(),
			).Warn("tool execution had errors")
		}

		// Emit tool call end events and close OTEL spans for regular tools
		for _, tc := range regularToolCalls {
			// Find result for this tool call
			var resultContent string
			var success bool
			for _, msg := range resultMessages {
				if msg.ToolCallID == tc.ID {
					for _, part := range msg.Content {
						if part.Text != nil {
							resultContent = *part.Text
						}
					}
					success = true
					break
				}
			}

			eventType := EventToolCallEnd
			if !success && toolErr != nil {
				eventType = EventToolCallError
			}

			// Compute per-tool duration and end OTEL span
			var perToolDuration int64
			if entry, ok := toolSpans[tc.ID]; ok {
				perToolDuration = time.Since(entry.start).Milliseconds()
				attrs.SetAgentToolCallResult(entry.span, success, perToolDuration, len(resultContent))
				if !success && toolErr != nil {
					telemetry.RecordError(entry.span, toolErr)
				}
				entry.span.End()
			}

			l.emitter.Emit(Event{
				Type:         eventType,
				SessionID:    input.SessionID,
				TurnNumber:   state.TurnNumber,
				Timestamp:    time.Now(),
				ToolCallID:   tc.ID,
				ToolName:     tc.Function.Name,
				ToolResult:   resultContent,
				ToolSuccess:  success,
				ToolDuration: toolDuration,
			})

			// Track result for persistence
			if state.ToolResults == nil {
				state.ToolResults = make(map[string]ToolResultMeta)
			}
			state.ToolResults[tc.ID] = ToolResultMeta{
				Result:     resultContent,
				Success:    success,
				DurationMs: perToolDuration,
			}
		}

		// Append tool messages to conversation (skip if synthetic results already appended)
		if len(syntheticResults) == 0 {
			state.Messages = append(state.Messages, resultMessages...)
		}

		// Check steer channel (non-blocking)
		if input.SteerCh != nil {
			select {
			case steerMsg, ok := <-input.SteerCh:
				if ok {
					role := gw.RoleUser
					if steerMsg.Role == "system" {
						role = gw.RoleSystem
					}
					state.Messages = append(state.Messages, gw.Message{
						Role:    role,
						Content: []gw.ContentPart{{Type: "text", Text: strPtr(steerMsg.Content)}},
					})
					l.emitter.Emit(Event{
						Type:       EventSteerReceived,
						SessionID:  input.SessionID,
						TurnNumber: state.TurnNumber,
						Timestamp:  time.Now(),
						Data: map[string]interface{}{
							"role":    steerMsg.Role,
							"content": steerMsg.Content,
						},
					})
				}
			default:
				// No steer message available, continue
			}
		}
	}

	// Build final tool calls JSON for persistence
	var toolCallsJSON json.RawMessage
	if len(state.Messages) > 0 {
		lastMsg := state.Messages[len(state.Messages)-1]
		if len(lastMsg.ToolCalls) > 0 {
			if data, err := json.Marshal(lastMsg.ToolCalls); err == nil {
				toolCallsJSON = data
			}
		}
	}

	l.emitter.Emit(Event{
		Type:       EventTurnEnd,
		SessionID:  input.SessionID,
		TurnNumber: state.TurnNumber,
		Timestamp:  time.Now(),
		Reason:     state.FinishReason,
		Usage: &UsageDelta{
			PromptTokens:     state.CumulativeUsage.PromptTokens,
			CompletionTokens: state.CumulativeUsage.CompletionTokens,
			TotalTokens:      state.CumulativeUsage.TotalTokens,
		},
		Data: map[string]interface{}{
			"assistant_text": state.LastAssistantText,
			"iterations":     state.IterationCount,
			"tool_calls":     state.TotalToolCalls,
			"tool_calls_json": string(toolCallsJSON),
		},
	})

	return state, nil
}

// callWithFallback attempts the primary LLM call and, on retriable failure,
// tries each fallback model in order. Returns the response, the provider that
// succeeded (so callers can reuse it), and any error.
func (l *Loop) callWithFallback(
	ctx context.Context,
	primaryProvider gw.ChatProvider,
	primaryModel string,
	req gw.ChatCompletionRequest,
	input *LoopInput,
	state *LoopState,
	onChunk func(string) error,
) (*gw.ChatCompletionResponse, gw.ChatProvider, error) {
	// Try the primary model first
	resp, err := l.executeLLMCall(ctx, primaryProvider, req, onChunk)
	if err == nil {
		return resp, primaryProvider, nil
	}

	// If no fallback configured or error is not retriable, return immediately
	if input.FallbackConfig == nil || !retrypolicy.IsRetryable(err) {
		return nil, nil, err
	}

	primaryErr := err
	logger.WithFields(
		"session_id", input.SessionID,
		"primary_model", primaryModel,
		"error", primaryErr.Error(),
	).Warn("primary model failed, attempting fallback")

	// Try each fallback model in order
	for _, fbModel := range input.FallbackConfig.Models {
		for attempt := 1; attempt <= input.FallbackConfig.MaxAttempts; attempt++ {
			l.emitter.Emit(Event{
				Type:              EventFallbackTriggered,
				SessionID:         input.SessionID,
				TurnNumber:        state.TurnNumber,
				Timestamp:         time.Now(),
				FallbackFromModel: primaryModel,
				FallbackToModel:   fbModel,
				FallbackAttempt:   int32(attempt),
			})

			// Resolve the fallback provider
			fbProvider, _, resolveErr := l.engine.ResolveProvider(ctx, fbModel)
			if resolveErr != nil {
				logger.WithFields(
					"session_id", input.SessionID,
					"fallback_model", fbModel,
					"error", resolveErr.Error(),
				).Warn("failed to resolve fallback model, trying next")
				break // Skip to next model
			}

			// Update the model in the request
			fbReq := req
			fbReq.Model = fbModel

			// Backoff before retry (skip on first attempt)
			if attempt > 1 && input.FallbackConfig.BackoffMs > 0 {
				select {
				case <-ctx.Done():
					return nil, nil, ctx.Err()
				case <-time.After(time.Duration(input.FallbackConfig.BackoffMs) * time.Millisecond):
				}
			}

			resp, err = l.executeLLMCall(ctx, fbProvider, fbReq, onChunk)
			if err == nil {
				l.emitter.Emit(Event{
					Type:              EventFallbackSucceeded,
					SessionID:         input.SessionID,
					TurnNumber:        state.TurnNumber,
					Timestamp:         time.Now(),
					FallbackFromModel: primaryModel,
					FallbackToModel:   fbModel,
					FallbackAttempt:   int32(attempt),
				})
				return resp, fbProvider, nil
			}

			if !retrypolicy.IsRetryable(err) {
				break // Non-retriable error, try next model
			}
		}
	}

	// All fallbacks exhausted
	l.emitter.Emit(Event{
		Type:              EventFallbackFailed,
		SessionID:         input.SessionID,
		TurnNumber:        state.TurnNumber,
		Timestamp:         time.Now(),
		FallbackFromModel: primaryModel,
		Error:             err.Error(),
	})
	return nil, nil, fmt.Errorf("all fallback models exhausted, last error: %w", err)
}

// executeLLMCall runs a single LLM call in streaming or unary mode.
func (l *Loop) executeLLMCall(
	ctx context.Context,
	provider gw.ChatProvider,
	req gw.ChatCompletionRequest,
	onChunk func(string) error,
) (*gw.ChatCompletionResponse, error) {
	if l.config.EnableStreaming {
		return l.engine.ExecuteTurnStream(ctx, provider, req, onChunk)
	}
	chatResp, err := provider.Chat(ctx, req)
	if err != nil {
		return nil, err
	}
	return &chatResp, nil
}
