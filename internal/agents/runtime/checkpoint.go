package runtime

import (
	"context"
	"encoding/json"

	agentscmd "github.com/everstacklabs/everstack/internal/commands/handlers/agents"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// CheckpointBuilder creates checkpoint functions that persist loop state via CQRS.
type CheckpointBuilder struct {
	sys *cqrs.System
}

// NewCheckpointBuilder creates a new checkpoint builder.
func NewCheckpointBuilder(sys *cqrs.System) *CheckpointBuilder {
	return &CheckpointBuilder{sys: sys}
}

// BuildFunc returns a checkpoint function for a specific session.
// The returned function dispatches a CompleteTurnCommand to persist turn data.
func (b *CheckpointBuilder) BuildFunc(sessionID, userInput string) func(ctx context.Context, state *LoopState) error {
	return func(ctx context.Context, state *LoopState) error {
		if b.sys == nil || b.sys.CommandBus == nil {
			logger.WithFields("session_id", sessionID).Warn("checkpoint: CQRS system not available, skipping")
			return nil
		}

		// Build tool calls JSON
		toolCallsJSON := "[]"
		if len(state.Messages) > 0 {
			// Find the last assistant message with tool calls
			for i := len(state.Messages) - 1; i >= 0; i-- {
				if len(state.Messages[i].ToolCalls) > 0 {
					if data, err := json.Marshal(state.Messages[i].ToolCalls); err == nil {
						toolCallsJSON = string(data)
					}
					break
				}
			}
		}

		// Determine session status from loop state
		sessionStatus := "running"
		if state.Done {
			switch state.FinishReason {
			case "stop", "end_turn":
				sessionStatus = "completed"
			case "error":
				sessionStatus = "failed"
			default:
				sessionStatus = "completed"
			}
		}

		errMsg := ""
		if state.FinishReason == "error" {
			errMsg = "turn failed"
		}

		// ExpectedTurnCount is the session turn_count before this turn completes.
		// TurnNumber is 1-based and incremented at the start of a turn, so the
		// expected prior count is TurnNumber - 1.
		expectedTurnCount := state.TurnNumber - 1

		cmd := agentscmd.NewCompleteTurnCommand(
			sessionID,
			state.TurnNumber,
			expectedTurnCount,
			userInput,
			state.LastAssistantText,
			toolCallsJSON,
			int32(state.CumulativeUsage.PromptTokens),
			int32(state.CumulativeUsage.CompletionTokens),
			int32(state.CumulativeUsage.TotalTokens),
			0, // latency calculated at turn level
			errMsg,
			sessionStatus,
		)

		if err := b.sys.CommandBus.Dispatch(ctx, cmd); err != nil {
			logger.WithFields(
				"session_id", sessionID,
				"turn_number", state.TurnNumber,
				"error", err.Error(),
			).Error("checkpoint: failed to persist turn")
			return err
		}

		logger.WithFields(
			"session_id", sessionID,
			"turn_number", state.TurnNumber,
			"status", sessionStatus,
		).Debug("checkpoint: turn persisted")

		return nil
	}
}
