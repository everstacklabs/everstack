package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	agentrt "github.com/everstacklabs/everstack/internal/agents/runtime"
	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/functions/toolloop"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	agentsquery "github.com/everstacklabs/everstack/internal/query/handlers/agents"
)

// SpawnConfig controls sub-agent spawning behavior.
type SpawnConfig struct {
	Enabled          bool          `json:"enabled"`
	MaxDepth         int           `json:"maxDepth"`
	MaxTotalSpawns   int           `json:"maxTotalSpawns"`
	ChildTimeout     time.Duration `json:"childTimeout"`
	TotalTokenBudget int           `json:"totalTokenBudget"`
	AllowedAgents    []string      `json:"allowedAgents"` // empty = allow all
}

// DefaultSpawnConfig returns the default spawn configuration.
func DefaultSpawnConfig() SpawnConfig {
	return SpawnConfig{
		Enabled:          false,
		MaxDepth:         3,
		MaxTotalSpawns:   10,
		ChildTimeout:     2 * time.Minute,
		TotalTokenBudget: 100000,
	}
}

// ParseSpawnConfig extracts the spawn configuration from the agent config map.
func ParseSpawnConfig(config map[string]interface{}) SpawnConfig {
	cfg := DefaultSpawnConfig()
	if config == nil {
		return cfg
	}
	spawnRaw, ok := config["spawn"]
	if !ok {
		return cfg
	}
	spawnMap, ok := spawnRaw.(map[string]interface{})
	if !ok {
		return cfg
	}

	if enabled, ok := spawnMap["enabled"].(bool); ok {
		cfg.Enabled = enabled
	}
	if maxDepth, ok := spawnMap["maxDepth"].(float64); ok && maxDepth >= 1 && maxDepth <= 10 {
		cfg.MaxDepth = int(maxDepth)
	}
	if maxSpawns, ok := spawnMap["maxTotalSpawns"].(float64); ok && maxSpawns >= 1 && maxSpawns <= 100 {
		cfg.MaxTotalSpawns = int(maxSpawns)
	}
	if timeout, ok := spawnMap["childTimeout"].(float64); ok && timeout >= 30 && timeout <= 600 {
		cfg.ChildTimeout = time.Duration(timeout) * time.Second
	}
	if budget, ok := spawnMap["totalTokenBudget"].(float64); ok && budget >= 1000 {
		cfg.TotalTokenBudget = int(budget)
	}
	if allowed, ok := spawnMap["allowedAgents"].([]interface{}); ok {
		for _, a := range allowed {
			if s, ok := a.(string); ok {
				cfg.AllowedAgents = append(cfg.AllowedAgents, s)
			}
		}
	}

	return cfg
}

// SpawnTracker tracks spawn tree state across parent and child agents.
type SpawnTracker struct {
	TreeID       string
	ParentNodeID *string // DB node ID of the parent spawn node (nil for root)
	CurrentDepth int
	SpawnCount   *atomic.Int32
	TokensUsed   *atomic.Int64
	Config       SpawnConfig
}

// NewSpawnTracker creates a new spawn tracker for the root agent.
func NewSpawnTracker(treeID string, config SpawnConfig) *SpawnTracker {
	return &SpawnTracker{
		TreeID:       treeID,
		CurrentDepth: 0,
		SpawnCount:   &atomic.Int32{},
		TokensUsed:   &atomic.Int64{},
		Config:       config,
	}
}

// CanSpawn checks if a new child agent can be spawned.
func (t *SpawnTracker) CanSpawn() error {
	if !t.Config.Enabled {
		return fmt.Errorf("sub-agent spawning is disabled")
	}
	if t.CurrentDepth >= t.Config.MaxDepth {
		return fmt.Errorf("maximum spawn depth reached (%d)", t.Config.MaxDepth)
	}
	if int(t.SpawnCount.Load()) >= t.Config.MaxTotalSpawns {
		return fmt.Errorf("maximum total spawns reached (%d)", t.Config.MaxTotalSpawns)
	}
	if t.Config.TotalTokenBudget > 0 && int(t.TokensUsed.Load()) >= t.Config.TotalTokenBudget {
		return fmt.Errorf("total token budget exhausted (%d)", t.Config.TotalTokenBudget)
	}
	return nil
}

// ChildTracker returns a new tracker for a child spawn with the given parent node ID.
func (t *SpawnTracker) ChildTracker(parentNodeID string) *SpawnTracker {
	return &SpawnTracker{
		TreeID:       t.TreeID,
		ParentNodeID: &parentNodeID,
		CurrentDepth: t.CurrentDepth + 1,
		SpawnCount:   t.SpawnCount,  // shared pointer to atomic
		TokensUsed:   t.TokensUsed,  // shared pointer to atomic
		Config:       t.Config,
	}
}

// SpawnAgentHandler handles the spawn_agent synthetic tool call.
// Implements SyntheticToolHandler for use with ToolInterceptor.
type SpawnAgentHandler struct {
	ServerCtx     context.Context
	Registry      *gw.Registry
	Router        *gw.Router
	ToolLoop      *toolloop.LoopManager
	Tracker       *SpawnTracker
	ParentEmitter *agentrt.Emitter
	ParentInput   *agentrt.LoopInput // set at execution time
	DB            *sqlx.DB           // Database for persisting spawn tree nodes (may be nil)
}

// Name returns the tool name for SyntheticToolHandler.
func (h *SpawnAgentHandler) Name() string { return "spawn_agent" }

// Definition returns the tool definition for SyntheticToolHandler.
func (h *SpawnAgentHandler) Definition() gw.ToolDefinition {
	return SpawnAgentToolDefinition()
}

// SpawnAgentToolDefinition returns the tool definition for spawn_agent.
func SpawnAgentToolDefinition() gw.ToolDefinition {
	return gw.ToolDefinition{
		Type: "function",
		Function: gw.ToolFunctionDef{
			Name:        "spawn_agent",
			Description: "Spawn a sub-agent to handle a specific subtask. The sub-agent runs independently and returns its result. Use this to delegate complex subtasks that benefit from focused attention.",
			Parameters: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"task": map[string]interface{}{
						"type":        "string",
						"description": "A clear description of the task for the sub-agent to accomplish.",
					},
					"agent_id": map[string]interface{}{
						"type":        "string",
						"description": "Optional: ID of a specific agent definition to use. If omitted, the sub-agent uses the same configuration as the parent.",
					},
					"context": map[string]interface{}{
						"type":        "string",
						"description": "Optional: Additional context or data to provide to the sub-agent.",
					},
				},
				"required": []string{"task"},
			},
		},
	}
}

// ExecuteWithParent runs the spawn_agent tool call with explicit parent input.
// This is the original Execute signature used by direct callers.
func (h *SpawnAgentHandler) ExecuteWithParent(ctx context.Context, args map[string]interface{}, parentInput *agentrt.LoopInput) (string, error) {
	h.ParentInput = parentInput
	return h.Execute(ctx, args)
}

// Execute runs the spawn_agent tool call (SyntheticToolHandler interface).
func (h *SpawnAgentHandler) Execute(ctx context.Context, args map[string]interface{}) (string, error) {
	parentInput := h.ParentInput
	if parentInput == nil {
		return "", fmt.Errorf("spawn_agent: parent input not set")
	}
	return h.execute(ctx, args, parentInput)
}

// execute is the internal implementation of the spawn_agent tool.
func (h *SpawnAgentHandler) execute(ctx context.Context, args map[string]interface{}, parentInput *agentrt.LoopInput) (string, error) {
	task, _ := args["task"].(string)
	if task == "" {
		return "", fmt.Errorf("task is required")
	}

	// Check spawn limits
	if err := h.Tracker.CanSpawn(); err != nil {
		return fmt.Sprintf("Cannot spawn sub-agent: %s. Please handle this task directly.", err.Error()), nil
	}

	agentID, _ := args["agent_id"].(string)

	// Check allowed agents authorization
	if agentID != "" && len(h.Tracker.Config.AllowedAgents) > 0 {
		allowed := false
		for _, a := range h.Tracker.Config.AllowedAgents {
			if a == agentID {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Sprintf("Agent %s is not in the allowed agents list for spawning.", agentID), nil
		}
	}

	h.Tracker.SpawnCount.Add(1)
	additionalContext, _ := args["context"].(string)

	// Persist spawn node to database
	nodeID := uuid.New().String()
	if h.DB != nil {
		_, err := h.DB.ExecContext(ctx, `
			INSERT INTO everstack.agent_spawn_trees
				(id, tree_id, parent_node_id, agent_id, depth, status, task, tenant_id)
			VALUES ($1, $2::uuid, $3, $4, $5, 'running', $6, $7::uuid)
		`, nodeID, h.Tracker.TreeID, nilIfEmpty(h.Tracker.ParentNodeID), nilIfEmptyStr(agentID),
			h.Tracker.CurrentDepth+1, truncateStr(task, 2000), parentInput.TenantID)
		if err != nil {
			logger.WithFields("error", err.Error(), "node_id", nodeID).Warn("spawn: failed to insert spawn tree node")
		}
	}

	// Load child agent config
	var childModel, childSystemPrompt string
	var childTools []string
	var childSampling gw.SamplingParams

	if agentID != "" {
		// Load specific agent definition
		agent, err := h.loadAgent(ctx, agentID)
		if err != nil {
			return fmt.Sprintf("Failed to load agent %s: %s", agentID, err.Error()), nil
		}
		childModel = agent.Model
		if agent.SystemPrompt.Valid {
			childSystemPrompt = agent.SystemPrompt.String
		}
		childTools = agent.Tools
		// Parse config for sampling params
		if len(agent.Config) > 0 {
			var cfg map[string]interface{}
			if json.Unmarshal(agent.Config, &cfg) == nil {
				if temp, ok := cfg["temperature"].(float64); ok {
					childSampling.Temperature = temp
				}
				if maxTok, ok := cfg["max_tokens"].(float64); ok {
					childSampling.MaxTokens = int(maxTok)
				}
			}
		}
	} else {
		// Use parent's config
		childModel = parentInput.Model
		childSystemPrompt = parentInput.SystemPrompt
		childTools = parentInput.Tools
		childSampling = parentInput.Sampling
	}

	// Build user input for child
	userInput := task
	if additionalContext != "" {
		userInput = fmt.Sprintf("%s\n\nAdditional context:\n%s", task, additionalContext)
	}

	// Create child runtime components
	childEngine := agentrt.NewEngine(h.Registry, h.Router, h.ToolLoop)
	childEmitter := agentrt.NewEmitter()
	// Forward child events to parent emitter with spawn metadata
	if h.ParentEmitter != nil {
		spawnDepth := h.Tracker.CurrentDepth + 1
		treeID := h.Tracker.TreeID
		taskSummary := truncateStr(task, 200)
		h.ParentEmitter.Emit(agentrt.Event{
			Type:      agentrt.EventSpawnStart,
			SessionID: parentInput.SessionID,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"spawn_depth":   spawnDepth,
				"spawn_tree_id": treeID,
				"spawn_task":    taskSummary,
				"agent_id":      agentID,
			},
		})
		childEmitter.AddSink(agentrt.EventSinkFunc(func(e agentrt.Event) error {
			e.Data = ensureDataMap(e.Data)
			e.Data["spawn_depth"] = spawnDepth
			e.Data["spawn_tree_id"] = treeID
			e.Data["spawn_task"] = taskSummary
			h.ParentEmitter.Emit(e)
			return nil
		}))
	}

	childConfig := agentrt.LoopConfig{
		MaxIterations:       25,
		MaxToolCallsPerTurn: 10,
		MaxHistoryMessages:  100,
		EnableStreaming:      false,
		TurnTimeout:         h.Tracker.Config.ChildTimeout,
	}

	childLoop := agentrt.NewLoop(childEngine, h.ToolLoop, childEmitter, childConfig)

	childInput := &agentrt.LoopInput{
		TenantID:     parentInput.TenantID,
		AgentID:      agentID,
		SessionID:    fmt.Sprintf("spawn_%s_%d", h.Tracker.TreeID, h.Tracker.SpawnCount.Load()),
		Model:        childModel,
		SystemPrompt: childSystemPrompt,
		Tools:        childTools,
		Sampling:     childSampling,
		UserInput:    userInput,
	}

	childState := &agentrt.LoopState{
		Messages: []gw.Message{},
	}

	// Run child with timeout
	childCtx, cancel := context.WithTimeout(ctx, h.Tracker.Config.ChildTimeout)
	defer cancel()

	logger.WithFields(
		"tree_id", h.Tracker.TreeID,
		"depth", h.Tracker.CurrentDepth+1,
		"task", truncateStr(task, 100),
		"agent_id", agentID,
	).Debug("spawning sub-agent")

	finalState, err := childLoop.Run(childCtx, childState, childInput)
	if err != nil {
		// Update spawn node as failed
		if h.DB != nil {
			_, dbErr := h.DB.ExecContext(ctx, `
				UPDATE everstack.agent_spawn_trees
				SET status = 'failed', result = $1, completed_at = NOW()
				WHERE id = $2
			`, truncateStr(err.Error(), 2000), nodeID)
			if dbErr != nil {
				logger.WithFields("error", dbErr.Error(), "node_id", nodeID).Warn("spawn: failed to update spawn tree node on error")
			}
		}
		if h.ParentEmitter != nil {
			h.ParentEmitter.Emit(agentrt.Event{
				Type:      agentrt.EventSpawnError,
				SessionID: parentInput.SessionID,
				Timestamp: time.Now(),
				Error:     err.Error(),
				Data: map[string]interface{}{
					"spawn_depth":   h.Tracker.CurrentDepth + 1,
					"spawn_tree_id": h.Tracker.TreeID,
					"spawn_task":    truncateStr(task, 200),
				},
			})
		}
		return fmt.Sprintf("Sub-agent failed: %s", err.Error()), nil
	}

	// Track token usage
	h.Tracker.TokensUsed.Add(int64(finalState.CumulativeUsage.TotalTokens))

	// Update spawn node as completed with results and token usage
	if h.DB != nil {
		_, dbErr := h.DB.ExecContext(ctx, `
			UPDATE everstack.agent_spawn_trees
			SET status = 'completed',
				result = $1,
				prompt_tokens = $2,
				completion_tokens = $3,
				total_tokens = $4,
				completed_at = NOW()
			WHERE id = $5
		`, truncateStr(finalState.LastAssistantText, 2000),
			finalState.CumulativeUsage.PromptTokens,
			finalState.CumulativeUsage.CompletionTokens,
			finalState.CumulativeUsage.TotalTokens,
			nodeID)
		if dbErr != nil {
			logger.WithFields("error", dbErr.Error(), "node_id", nodeID).Warn("spawn: failed to update spawn tree node on completion")
		}
	}

	if h.ParentEmitter != nil {
		h.ParentEmitter.Emit(agentrt.Event{
			Type:      agentrt.EventSpawnEnd,
			SessionID: parentInput.SessionID,
			Timestamp: time.Now(),
			Usage: &agentrt.UsageDelta{
				PromptTokens:     finalState.CumulativeUsage.PromptTokens,
				CompletionTokens: finalState.CumulativeUsage.CompletionTokens,
				TotalTokens:      finalState.CumulativeUsage.TotalTokens,
			},
			Data: map[string]interface{}{
				"spawn_depth":   h.Tracker.CurrentDepth + 1,
				"spawn_tree_id": h.Tracker.TreeID,
				"spawn_task":    truncateStr(task, 200),
				"result":        truncateStr(finalState.LastAssistantText, 500),
				"iterations":    finalState.IterationCount,
			},
		})
	}

	logger.WithFields(
		"tree_id", h.Tracker.TreeID,
		"depth", h.Tracker.CurrentDepth+1,
		"tokens", finalState.CumulativeUsage.TotalTokens,
		"iterations", finalState.IterationCount,
	).Debug("sub-agent completed")

	if finalState.LastAssistantText != "" {
		return finalState.LastAssistantText, nil
	}

	return "Sub-agent completed but produced no output.", nil
}

// loadAgent loads an agent definition via CQRS.
func (h *SpawnAgentHandler) loadAgent(ctx context.Context, agentID string) (*agentsquery.AgentDefinitionReadModel, error) {
	sys, err := cqrs.GetSystemFromContext(ctx)
	if err != nil && h.ServerCtx != nil {
		sys, err = cqrs.GetSystemFromContext(h.ServerCtx)
	}
	if err != nil {
		return nil, fmt.Errorf("CQRS system not available: %w", err)
	}

	tenantID := contextkeys.GetTenantID(ctx)
	q := agentsquery.NewGetAgentByIDQuery(agentID, tenantID)
	res, err := sys.QueryBus.Execute(ctx, q)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("agent not found")
	}

	var data interface{} = res
	if resp, ok := res.(*query.Response); ok {
		data = resp.Data
	}

	agent, ok := data.(*agentsquery.AgentDefinitionReadModel)
	if !ok {
		return nil, fmt.Errorf("unexpected data type for agent")
	}
	return agent, nil
}

func ensureDataMap(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return make(map[string]interface{})
	}
	return m
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func nilIfEmpty(s *string) interface{} {
	if s == nil || *s == "" {
		return nil
	}
	return *s
}

func nilIfEmptyStr(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
