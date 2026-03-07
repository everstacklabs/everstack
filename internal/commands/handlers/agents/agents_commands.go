package agents

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/everstacklabs/everstack/internal/commands"
)

// CreateAgentCommand creates a new agent definition.
type CreateAgentCommand struct {
	commands.BaseCommand
	TenantID            string                 `json:"tenant_id"`
	Name                string                 `json:"name"`
	Description         string                 `json:"description"`
	Model               string                 `json:"model"`
	SystemPrompt        string                 `json:"system_prompt"`
	Tools               []string               `json:"tools"`
	Config              map[string]interface{} `json:"config"`
	MaxTurns            int32                  `json:"max_turns"`
	MaxToolCallsPerTurn int32                  `json:"max_tool_calls_per_turn"`
	Mode                string                 `json:"mode"`
	MaxSteps            *int32                 `json:"max_steps,omitempty"`
	TaskPermissionMode  string                 `json:"task_permission_mode"`
	Hidden              bool                   `json:"hidden"`
	Color               *string                `json:"color,omitempty"`
	WorkingDirectory    *string                `json:"working_directory,omitempty"`
	MentionAlias        *string                `json:"mention_alias,omitempty"`
}

func NewCreateAgentCommand(
	tenantID, name, description, model, systemPrompt string,
	tools []string,
	config map[string]interface{},
	maxTurns, maxToolCallsPerTurn int32,
	mode string,
	maxSteps *int32,
	taskPermissionMode string,
	hidden bool,
	color, workingDirectory, mentionAlias *string,
	userID, traceID string,
) *CreateAgentCommand {
	return &CreateAgentCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
		},
		TenantID:            tenantID,
		Name:                name,
		Description:         description,
		Model:               model,
		SystemPrompt:        systemPrompt,
		Tools:               tools,
		Config:              config,
		MaxTurns:            maxTurns,
		MaxToolCallsPerTurn: maxToolCallsPerTurn,
		Mode:                mode,
		MaxSteps:            maxSteps,
		TaskPermissionMode:  taskPermissionMode,
		Hidden:              hidden,
		Color:               color,
		WorkingDirectory:    workingDirectory,
		MentionAlias:        mentionAlias,
	}
}

func (c CreateAgentCommand) AggregateID() string { return c.ID }
func (c CreateAgentCommand) CommandType() string  { return "CreateAgent" }
func (c CreateAgentCommand) Validate() error {
	if c.Name == "" {
		return fmt.Errorf("name cannot be empty")
	}
	if c.Model == "" {
		return fmt.Errorf("model cannot be empty")
	}
	return nil
}

// UpdateAgentCommand updates an existing agent definition.
type UpdateAgentCommand struct {
	commands.BaseCommand
	AgentID             string                 `json:"agent_id"`
	TenantID            string                 `json:"tenant_id"`
	Name                *string                `json:"name,omitempty"`
	Description         *string                `json:"description,omitempty"`
	Model               *string                `json:"model,omitempty"`
	SystemPrompt        *string                `json:"system_prompt,omitempty"`
	Tools               []string               `json:"tools,omitempty"`
	Config              map[string]interface{} `json:"config,omitempty"`
	MaxTurns            *int32                 `json:"max_turns,omitempty"`
	MaxToolCallsPerTurn *int32                 `json:"max_tool_calls_per_turn,omitempty"`
	Enabled             *bool                  `json:"enabled,omitempty"`
	Mode                *string                `json:"mode,omitempty"`
	MaxSteps            *int32                 `json:"max_steps,omitempty"`
	TaskPermissionMode  *string                `json:"task_permission_mode,omitempty"`
	Hidden              *bool                  `json:"hidden,omitempty"`
	Color               *string                `json:"color,omitempty"`
	WorkingDirectory    *string                `json:"working_directory,omitempty"`
	MentionAlias        *string                `json:"mention_alias,omitempty"`
}

func NewUpdateAgentCommand(agentID, tenantID, userID, traceID string) *UpdateAgentCommand {
	return &UpdateAgentCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
		},
		AgentID:  agentID,
		TenantID: tenantID,
	}
}

func (c UpdateAgentCommand) AggregateID() string { return c.AgentID }
func (c UpdateAgentCommand) CommandType() string  { return "UpdateAgent" }
func (c UpdateAgentCommand) Validate() error {
	if c.AgentID == "" {
		return fmt.Errorf("agent_id cannot be empty")
	}
	return nil
}

// DeleteAgentCommand deletes an agent definition.
type DeleteAgentCommand struct {
	commands.BaseCommand
	AgentID  string `json:"agent_id"`
	TenantID string `json:"tenant_id"`
}

func NewDeleteAgentCommand(agentID, tenantID, userID, traceID string) *DeleteAgentCommand {
	return &DeleteAgentCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
		},
		AgentID:  agentID,
		TenantID: tenantID,
	}
}

func (c DeleteAgentCommand) AggregateID() string { return c.AgentID }
func (c DeleteAgentCommand) CommandType() string  { return "DeleteAgent" }
func (c DeleteAgentCommand) Validate() error {
	if c.AgentID == "" {
		return fmt.Errorf("agent_id cannot be empty")
	}
	return nil
}

// CreateSessionCommand creates a new agent session.
// Exactly one of AgentID or TrooperID must be set.
type CreateSessionCommand struct {
	commands.BaseCommand
	TenantID    string                 `json:"tenant_id"`
	AgentID     string                 `json:"agent_id"`
	TrooperID string                 `json:"trooper_id,omitempty"`
	Metadata    map[string]interface{} `json:"metadata"`
}

func NewCreateSessionCommand(tenantID, agentID string, metadata map[string]interface{}, userID, traceID string) *CreateSessionCommand {
	return &CreateSessionCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
		},
		TenantID: tenantID,
		AgentID:  agentID,
		Metadata: metadata,
	}
}

func (c CreateSessionCommand) AggregateID() string { return c.ID }
func (c CreateSessionCommand) CommandType() string  { return "CreateAgentSession" }
func (c CreateSessionCommand) Validate() error {
	if c.AgentID == "" && c.TrooperID == "" {
		return fmt.Errorf("exactly one of agent_id or trooper_id must be set")
	}
	if c.AgentID != "" && c.TrooperID != "" {
		return fmt.Errorf("exactly one of agent_id or trooper_id must be set, not both")
	}
	return nil
}

// RunTurnCommand runs a single turn in an agent session.
type RunTurnCommand struct {
	commands.BaseCommand
	TenantID  string `json:"tenant_id"`
	SessionID string `json:"session_id"`
	UserInput string `json:"user_input"`
}

func NewRunTurnCommand(tenantID, sessionID, userInput, userID, traceID string) *RunTurnCommand {
	return &RunTurnCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
		},
		TenantID:  tenantID,
		SessionID: sessionID,
		UserInput: userInput,
	}
}

func (c RunTurnCommand) AggregateID() string { return c.SessionID }
func (c RunTurnCommand) CommandType() string  { return "RunAgentTurn" }
func (c RunTurnCommand) Validate() error {
	if c.SessionID == "" {
		return fmt.Errorf("session_id cannot be empty")
	}
	if c.UserInput == "" {
		return fmt.Errorf("user_input cannot be empty")
	}
	return nil
}

// CancelSessionCommand cancels a running session.
type CancelSessionCommand struct {
	commands.BaseCommand
	TenantID  string `json:"tenant_id"`
	SessionID string `json:"session_id"`
}

func NewCancelSessionCommand(tenantID, sessionID, userID, traceID string) *CancelSessionCommand {
	return &CancelSessionCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
		},
		TenantID:  tenantID,
		SessionID: sessionID,
	}
}

func (c CancelSessionCommand) AggregateID() string { return c.SessionID }
func (c CancelSessionCommand) CommandType() string  { return "CancelAgentSession" }
func (c CancelSessionCommand) Validate() error {
	if c.SessionID == "" {
		return fmt.Errorf("session_id cannot be empty")
	}
	return nil
}

// CompleteTurnCommand records a completed turn (used internally by the runtime engine).
type CompleteTurnCommand struct {
	commands.BaseCommand
	SessionID         string `json:"session_id"`
	TurnNumber        int32  `json:"turn_number"`
	ExpectedTurnCount int32  `json:"expected_turn_count"` // Optimistic concurrency: expected session turn_count before this turn
	UserInput         string `json:"user_input"`
	AssistantOutput   string `json:"assistant_output"`
	ToolCalls         string `json:"tool_calls"` // JSON
	PromptTokens      int32  `json:"prompt_tokens"`
	CompletionTokens  int32  `json:"completion_tokens"`
	TotalTokens       int32  `json:"total_tokens"`
	LatencyMs         int64  `json:"latency_ms"`
	Error             string `json:"error"`
	SessionStatus     string `json:"session_status"`
}

func NewCompleteTurnCommand(sessionID string, turnNumber, expectedTurnCount int32, userInput, assistantOutput, toolCalls string,
	promptTokens, completionTokens, totalTokens int32, latencyMs int64, errMsg, sessionStatus string,
) *CompleteTurnCommand {
	return &CompleteTurnCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		SessionID:         sessionID,
		TurnNumber:        turnNumber,
		ExpectedTurnCount: expectedTurnCount,
		UserInput:         userInput,
		AssistantOutput:   assistantOutput,
		ToolCalls:         toolCalls,
		PromptTokens:      promptTokens,
		CompletionTokens:  completionTokens,
		TotalTokens:       totalTokens,
		LatencyMs:         latencyMs,
		Error:             errMsg,
		SessionStatus:     sessionStatus,
	}
}

func (c CompleteTurnCommand) AggregateID() string { return c.SessionID }
func (c CompleteTurnCommand) CommandType() string  { return "CompleteAgentTurn" }
func (c CompleteTurnCommand) Validate() error {
	if c.SessionID == "" {
		return fmt.Errorf("session_id cannot be empty")
	}
	return nil
}

// CompleteSessionCommand explicitly completes a session (user/API requested).
type CompleteSessionCommand struct {
	commands.BaseCommand
	TenantID  string `json:"tenant_id"`
	SessionID string `json:"session_id"`
}

func NewCompleteSessionCommand(tenantID, sessionID, userID, traceID string) *CompleteSessionCommand {
	return &CompleteSessionCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
			UserID:    userID,
			TraceID:   traceID,
		},
		TenantID:  tenantID,
		SessionID: sessionID,
	}
}

func (c CompleteSessionCommand) AggregateID() string { return c.SessionID }
func (c CompleteSessionCommand) CommandType() string  { return "CompleteAgentSession" }
func (c CompleteSessionCommand) Validate() error {
	if c.SessionID == "" {
		return fmt.Errorf("session_id cannot be empty")
	}
	return nil
}

// RequestApprovalCommand creates a HITL approval review for tool calls.
type RequestApprovalCommand struct {
	commands.BaseCommand
	ReviewID      string          `json:"review_id"`
	SessionID     string          `json:"session_id"`
	TenantID      string          `json:"tenant_id"`
	AgentID       string          `json:"agent_id"`
	TurnNumber    int32           `json:"turn_number"`
	Iteration     int32           `json:"iteration"`
	ToolCalls     json.RawMessage `json:"tool_calls"`
	DefaultAction string          `json:"default_action"`
	ExpiresAt     time.Time       `json:"expires_at"`
}

func NewRequestApprovalCommand(
	reviewID, sessionID, tenantID, agentID string,
	turnNumber, iteration int32,
	toolCalls json.RawMessage,
	defaultAction string,
	expiresAt time.Time,
) *RequestApprovalCommand {
	return &RequestApprovalCommand{
		BaseCommand: commands.BaseCommand{
			ID:        uuid.New().String(),
			Timestamp: time.Now(),
		},
		ReviewID:      reviewID,
		SessionID:     sessionID,
		TenantID:      tenantID,
		AgentID:       agentID,
		TurnNumber:    turnNumber,
		Iteration:     iteration,
		ToolCalls:     toolCalls,
		DefaultAction: defaultAction,
		ExpiresAt:     expiresAt,
	}
}

func (c RequestApprovalCommand) AggregateID() string { return c.ReviewID }
func (c RequestApprovalCommand) CommandType() string  { return "RequestApproval" }
func (c RequestApprovalCommand) Validate() error {
	if c.ReviewID == "" {
		return fmt.Errorf("review_id cannot be empty")
	}
	if c.SessionID == "" {
		return fmt.Errorf("session_id cannot be empty")
	}
	return nil
}
