package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/everstacklabs/everstack/internal/commands/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/database"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ChatCommandHandler handles chat completion commands.
type ChatCommandHandler struct{}

// NewChatCommandHandler creates a new chat command handler.
func NewChatCommandHandler() *ChatCommandHandler {
	return &ChatCommandHandler{}
}

// CommandType returns the command type this handler processes.
func (h *ChatCommandHandler) CommandType() string {
	return "ProcessChat"
}

// Handle processes a ProcessChatCommand and produces events.
func (h *ChatCommandHandler) Handle(ctx context.Context, cmd commands.Command) ([]database.Event, error) {
	chatCmd, ok := cmd.(*gateway.ProcessChatCommand)
	if !ok {
		return nil, fmt.Errorf("invalid command type, expected ProcessChatCommand")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	now := time.Now()

	logger.WithFields(
		"command_id", chatCmd.ID,
		"model", chatCmd.Model,
		"stream", chatCmd.Stream,
		"message_count", len(chatCmd.Messages),
		"user_id", chatCmd.UserID,
		"correlation_id", correlationID,
	).Debug("processing chat command")

	// Create events based on the command
	events := []database.Event{}

	// hash API key
	hashVal := HashAPIKey(chatCmd.APIKey)
	if hv, ok := apikeylib.Hash(chatCmd.APIKey); ok {
		hashVal = hv
	}
	// 1. Chat session started event
	sessionStartedPayload := map[string]interface{}{
		"session_id":     chatCmd.ID,
		"user_id":        chatCmd.UserID,
		"api_key":        hashVal, // Hash for privacy
		"model":          chatCmd.Model,
		"provider":       chatCmd.Provider,
		"stream":         chatCmd.Stream,
		"message_count":  len(chatCmd.Messages),
		"temperature":    chatCmd.Temperature,
		"max_tokens":     chatCmd.MaxTokens,
		"correlation_id": correlationID,
		"metadata":       chatCmd.RequestMetadata,
		"started_at":     now.Format(time.RFC3339),
		// Completion fields will be filled when session completes
		"completed_at":  nil,
		"duration_ms":   nil,
		"tokens_used":   nil,
		"success":       nil,
		"error_code":    nil,
		"error_message": nil,
	}

	sessionStartedData, _ := json.Marshal(sessionStartedPayload)
	events = append(events, database.Event{
		ID:        uuid.New().String(),
		Type:      "chat.session.started",
		Stream:    "chat-sessions",
		Payload:   sessionStartedData,
		CreatedAt: now.Unix(),
	})

	// 2. Individual message events
	for i, msg := range chatCmd.Messages {
		messagePayload := map[string]interface{}{
			"session_id":     chatCmd.ID,
			"message_index":  i,
			"role":           msg.Role,
			"content":        msg.Content,
			"name":           msg.Name,
			"extra":          msg.Extra,
			"correlation_id": correlationID,
			"timestamp":      now.Format(time.RFC3339),
		}

		messageData, _ := json.Marshal(messagePayload)
		events = append(events, database.Event{
			ID:        uuid.New().String(),
			Type:      "chat.message.processed",
			Stream:    "chat-messages",
			Payload:   messageData,
			CreatedAt: now.Unix(),
		})
	}

	// 3. Model selection event (for load balancer analytics)
	modelSelectionPayload := map[string]interface{}{
		"session_id":      chatCmd.ID,
		"requested_model": chatCmd.Model,
		"user_id":         chatCmd.UserID,
		"api_key_hash":    hashVal,
		"correlation_id":  correlationID,
		"timestamp":       now.Format(time.RFC3339),
	}

	modelSelectionData, _ := json.Marshal(modelSelectionPayload)
	events = append(events, database.Event{
		ID:        uuid.New().String(),
		Type:      "model.selection.requested",
		Stream:    "model-selections",
		Payload:   modelSelectionData,
		CreatedAt: now.Unix(),
	})

	logger.WithFields(
		"command_id", chatCmd.ID,
		"event_count", len(events),
		"correlation_id", correlationID,
	).Info("chat command processed, events generated")

	return events, nil
}

// hashAPIKey creates a consistent hash of the API key for privacy.
func HashAPIKey(apiKey string) string {
	if apiKey == "" {
		return ""
	}
	// Simple hash for demo - in production use proper cryptographic hash
	hash := 0
	for _, c := range apiKey {
		hash = hash*31 + int(c)
	}
	return fmt.Sprintf("hash_%x", hash)
}
