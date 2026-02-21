package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
)

// AskUserHandler is a synthetic tool that lets the LLM ask the user a question
// mid-conversation and block until the user responds (or a timeout fires).
type AskUserHandler struct {
	Emitter    *agentrt.Emitter
	SessionID  string
	RequestCh  chan<- agentrt.UserInputRequest
	ResponseCh <-chan agentrt.UserInputResponse
}

func (h *AskUserHandler) Name() string { return "ask_user" }

func (h *AskUserHandler) Definition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "ask_user",
			Description: "Ask the user a question and wait for their response. ONLY use this tool when you genuinely cannot proceed without information the user has not provided and that you cannot reasonably infer from context. Do NOT use this to confirm actions, ask for permission, or seek validation — just proceed with the best approach. Examples of valid uses: the user's request is truly ambiguous with multiple conflicting interpretations, or you need credentials/secrets the user hasn't shared.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"question": map[string]interface{}{
						"type":        "string",
						"description": "The question to ask the user.",
					},
					"options": map[string]interface{}{
						"type":        "array",
						"description": "Optional list of choices for the user to select from. The user can also type a freeform response.",
						"items": map[string]interface{}{
							"type": "string",
						},
					},
					"timeout_seconds": map[string]interface{}{
						"type":        "integer",
						"description": "How long to wait for the user's response in seconds. Default: 300 (5 minutes).",
					},
				},
				"required": []string{"question"},
			},
		},
	}
}

func (h *AskUserHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	question, _ := args["question"].(string)
	question = strings.TrimSpace(question)
	if question == "" {
		return "", fmt.Errorf("question is required")
	}

	// Parse optional options
	var options []string
	if optRaw, ok := args["options"].([]interface{}); ok {
		seen := make(map[string]struct{}, len(optRaw))
		for _, o := range optRaw {
			if s, ok := o.(string); ok {
				v := strings.TrimSpace(s)
				if v == "" {
					continue
				}
				if _, exists := seen[v]; exists {
					continue
				}
				seen[v] = struct{}{}
				options = append(options, v)
			}
		}
	}

	// Parse timeout (default 300s / 5 min)
	timeoutSec := 300
	if ts, ok := args["timeout_seconds"].(float64); ok && ts > 0 {
		timeoutSec = int(ts)
	}

	inputID := uuid.New().String()

	// Emit user_input.requested event so the frontend renders the input card
	if h.Emitter != nil {
		h.Emitter.Emit(agentrt.Event{
			Type:        agentrt.EventUserInputRequested,
			SessionID:   h.SessionID,
			Timestamp:   time.Now(),
			UserInputID: inputID,
			Data: map[string]interface{}{
				"input_id":        inputID,
				"question":        question,
				"options":         options,
				"timeout_seconds": timeoutSec,
			},
		})
	}

	// Send request to SessionManager for gate registration
	req := agentrt.UserInputRequest{
		InputID:    inputID,
		SessionID:  h.SessionID,
		Question:   question,
		Options:    options,
		TimeoutSec: timeoutSec,
	}
	select {
	case h.RequestCh <- req:
	case <-ctx.Done():
		if h.Emitter != nil {
			h.Emitter.Emit(agentrt.Event{
				Type:        agentrt.EventUserInputCancelled,
				SessionID:   h.SessionID,
				Timestamp:   time.Now(),
				UserInputID: inputID,
				Reason:      "context_cancelled",
			})
		}
		return "", ctx.Err()
	}

	// Block waiting for user response, timeout, or cancellation
	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			if h.Emitter != nil {
				h.Emitter.Emit(agentrt.Event{
					Type:        agentrt.EventUserInputCancelled,
					SessionID:   h.SessionID,
					Timestamp:   time.Now(),
					UserInputID: inputID,
					Reason:      "context_cancelled",
				})
			}
			return "", ctx.Err()

		case resp := <-h.ResponseCh:
			if h.Emitter != nil {
				h.Emitter.Emit(agentrt.Event{
					Type:        agentrt.EventUserInputReceived,
					SessionID:   h.SessionID,
					Timestamp:   time.Now(),
					UserInputID: inputID,
					Data: map[string]interface{}{
						"response": resp.Text,
					},
				})
			}
			return resp.Text, nil

		case <-timer.C:
			if h.Emitter != nil {
				h.Emitter.Emit(agentrt.Event{
					Type:        agentrt.EventUserInputCancelled,
					SessionID:   h.SessionID,
					Timestamp:   time.Now(),
					UserInputID: inputID,
					Reason:      "timeout",
				})
			}
			return "User did not respond within the timeout period.", nil

		case <-heartbeat.C:
			if h.Emitter != nil {
				h.Emitter.Emit(agentrt.Event{
					Type:        agentrt.EventUserInputHeartbeat,
					SessionID:   h.SessionID,
					Timestamp:   time.Now(),
					UserInputID: inputID,
				})
			}
		}
	}
}
