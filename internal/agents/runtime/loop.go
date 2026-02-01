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
)

// LoopConfig controls the agent loop behavior.
type LoopConfig struct {
	MaxIterations       int32         // Max LLM->tool cycles per user message (default: 25)
	MaxToolCallsPerTurn int32         // Max tool calls across all iterations (default: 10)
	MaxHistoryMessages  int32         // Max conversation messages to include in LLM context (0 = unlimited, default: 100)
	EnableStreaming      bool          // Stream text deltas to EventSink (default: true)
	TurnTimeout         time.Duration // Per-turn timeout including all iterations (default: 5m)
}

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

	// Build tool definitions ONCE from DB
	var toolDefs []gw.ToolDefinition
	if l.toolLoop != nil && l.toolLoop.IsEnabled() && len(input.Tools) > 0 {
		toolDefs, err = l.toolLoop.BuildToolDefinitions(turnCtx, input.TenantID, input.Tools)
		if err != nil {
			logger.WithFields(
				"agent_id", input.AgentID,
				"session_id", input.SessionID,
				"error", err.Error(),
			).Warn("failed to build tool definitions, continuing without tools")
		}
	}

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

		// Execute LLM call
		llmStart := time.Now()
		var resp *gw.ChatCompletionResponse

		if l.config.EnableStreaming {
			resp, err = l.engine.ExecuteTurnStream(turnCtx, chatProvider, req, func(textDelta string) error {
				l.emitter.Emit(Event{
					Type:       EventLLMChunk,
					SessionID:  input.SessionID,
					TurnNumber: state.TurnNumber,
					Timestamp:  time.Now(),
					TextDelta:  textDelta,
				})
				return nil
			})
		} else {
			var chatResp gw.ChatCompletionResponse
			chatResp, err = chatProvider.Chat(turnCtx, req)
			if err == nil {
				resp = &chatResp
			}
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

		// Check if tool execution is needed
		shouldLoop := l.toolLoop != nil && l.toolLoop.IsEnabled() && l.toolLoop.ShouldExecuteToolLoop(resp)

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

		// Tool execution phase
		toolCalls := l.toolLoop.ExtractToolCalls(resp)
		state.TotalToolCalls += int32(len(toolCalls))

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

		// Emit tool call start events
		for _, tc := range toolCalls {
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

		// Execute tool calls via the tool loop manager
		execCtx := &toolloop.ExecutionContext{
			RequestID:     uuid.New().String(),
			TenantID:      input.TenantID,
			CorrelationID: input.SessionID,
		}

		toolStart := time.Now()
		resultMessages, toolErr := l.toolLoop.ExecuteToolLoop(turnCtx, execCtx, resp)
		toolDuration := time.Since(toolStart).Milliseconds()

		if toolErr != nil {
			logger.WithFields(
				"session_id", input.SessionID,
				"error", toolErr.Error(),
			).Warn("tool execution had errors")
		}

		// Emit tool call end events
		for _, tc := range toolCalls {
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
		}

		// Append tool messages to conversation
		state.Messages = append(state.Messages, resultMessages...)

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
