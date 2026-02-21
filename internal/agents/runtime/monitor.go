package runtime

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// CompactionTier identifies the urgency level of a compaction request.
type CompactionTier string

const (
	CompactionTierBackground CompactionTier = "background"
	CompactionTierAggressive CompactionTier = "aggressive"
	CompactionTierEmergency  CompactionTier = "emergency"
)

// MonitorConfig controls the context compaction monitor.
type MonitorConfig struct {
	Enabled             bool    `json:"enabled"`
	MaxContextTokens    int     `json:"max_context_tokens"`
	BackgroundThreshold float64 `json:"background_threshold"` // 0.80
	AggressiveThreshold float64 `json:"aggressive_threshold"` // 0.85
	EmergencyThreshold  float64 `json:"emergency_threshold"`  // 0.95
	SummarizationModel  string  `json:"summarization_model"`  // e.g. "gpt-4o-mini"
}

// DefaultMonitorConfig returns sensible defaults.
func DefaultMonitorConfig() MonitorConfig {
	return MonitorConfig{
		Enabled:             false,
		MaxContextTokens:    128000,
		BackgroundThreshold: 0.80,
		AggressiveThreshold: 0.85,
		EmergencyThreshold:  0.95,
		SummarizationModel:  "gpt-4o-mini",
	}
}

// ParseMonitorConfig extracts monitor configuration from agent config.
func ParseMonitorConfig(config map[string]interface{}) MonitorConfig {
	cfg := DefaultMonitorConfig()
	if config == nil {
		return cfg
	}
	monitorRaw, ok := config["monitor"]
	if !ok {
		return cfg
	}
	monitorMap, ok := monitorRaw.(map[string]interface{})
	if !ok {
		return cfg
	}

	if enabled, ok := monitorMap["enabled"].(bool); ok {
		cfg.Enabled = enabled
	}
	if maxTokens, ok := monitorMap["max_context_tokens"].(float64); ok && maxTokens >= 1000 {
		cfg.MaxContextTokens = int(maxTokens)
	}
	if bg, ok := monitorMap["background_threshold"].(float64); ok && bg > 0 && bg < 1 {
		cfg.BackgroundThreshold = bg
	}
	if ag, ok := monitorMap["aggressive_threshold"].(float64); ok && ag > 0 && ag < 1 {
		cfg.AggressiveThreshold = ag
	}
	if em, ok := monitorMap["emergency_threshold"].(float64); ok && em > 0 && em < 1 {
		cfg.EmergencyThreshold = em
	}
	if model, ok := monitorMap["summarization_model"].(string); ok && model != "" {
		cfg.SummarizationModel = model
	}
	return cfg
}

// CompactRequest tells the loop to replace a range of messages with a summary.
type CompactRequest struct {
	ReplaceStart   int            // index in messages to start replacing
	ReplaceEnd     int            // index in messages to stop replacing (exclusive)
	SummaryMessage gw.Message     // the replacement summary message
	Tier           CompactionTier // urgency tier
	FreedTokens    int            // estimated tokens freed
}

// ContextSummary tracks a single compaction event.
type ContextSummary struct {
	Tier        CompactionTier
	Content     string
	FreedTokens int
	CreatedAt   time.Time
}

// Monitor observes token usage per-session and triggers compaction when
// context window utilization exceeds configured thresholds.
type Monitor struct {
	config       MonitorConfig
	engine       *Engine
	emitter      *Emitter
	compactCh    chan CompactRequest
	summaryStack []ContextSummary
	mu           sync.Mutex
	sessionID    string
}

// NewMonitor creates a new context compaction monitor.
func NewMonitor(config MonitorConfig, engine *Engine, emitter *Emitter, sessionID string) *Monitor {
	return &Monitor{
		config:    config,
		engine:    engine,
		emitter:   emitter,
		compactCh: make(chan CompactRequest, 4),
		sessionID: sessionID,
	}
}

// SetEmitter sets the emitter after construction (for deferred wiring).
func (m *Monitor) SetEmitter(e *Emitter) { m.emitter = e }

// CompactCh returns the channel the loop reads compaction requests from.
func (m *Monitor) CompactCh() <-chan CompactRequest {
	return m.compactCh
}

// ObserveTurnEnd is called by the loop after each LLM call with the actual
// prompt token count from the response. It decides whether compaction is needed.
func (m *Monitor) ObserveTurnEnd(ctx context.Context, messages []gw.Message, promptTokens int) {
	if !m.config.Enabled || m.config.MaxContextTokens <= 0 {
		return
	}

	ratio := float64(promptTokens) / float64(m.config.MaxContextTokens)

	if ratio >= m.config.EmergencyThreshold {
		m.emergencyTruncate(messages)
	} else if ratio >= m.config.AggressiveThreshold {
		m.summarize(ctx, messages, 0.60, CompactionTierAggressive)
	} else if ratio >= m.config.BackgroundThreshold {
		m.summarize(ctx, messages, 0.30, CompactionTierBackground)
	}
}

// emergencyTruncate keeps only the system prompt + last 20 messages.
// No LLM call. Immediate.
func (m *Monitor) emergencyTruncate(messages []gw.Message) {
	if len(messages) <= 21 {
		return
	}

	m.emitter.Emit(Event{
		Type:      EventCompactionTriggered,
		SessionID: m.sessionID,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"tier":          string(CompactionTierEmergency),
			"message_count": len(messages),
		},
	})

	// Keep system prompt (index 0) + last 20 messages
	keepStart := len(messages) - 20
	if keepStart <= 1 {
		return
	}

	summaryText := fmt.Sprintf("[Context compacted: %d earlier messages were removed to free context space. The conversation continues below.]", keepStart-1)
	freedTokens := EstimateTokens(messages[1:keepStart])

	req := CompactRequest{
		ReplaceStart: 1,
		ReplaceEnd:   keepStart,
		SummaryMessage: gw.Message{
			Role:    gw.RoleSystem,
			Content: []gw.ContentPart{{Type: "text", Text: strPtr(summaryText)}},
		},
		Tier:        CompactionTierEmergency,
		FreedTokens: freedTokens,
	}

	select {
	case m.compactCh <- req:
		m.mu.Lock()
		m.summaryStack = append(m.summaryStack, ContextSummary{
			Tier:        CompactionTierEmergency,
			Content:     summaryText,
			FreedTokens: freedTokens,
			CreatedAt:   time.Now(),
		})
		m.mu.Unlock()
	default:
		logger.WithFields("session_id", m.sessionID).
			Warn("monitor: compact channel full, skipping emergency truncation")
	}
}

// summarize uses an LLM call to summarize the oldest portion of messages.
func (m *Monitor) summarize(ctx context.Context, messages []gw.Message, fraction float64, tier CompactionTier) {
	// Find non-system messages to summarize
	startIdx := 1 // skip system prompt
	if len(messages) > 0 && messages[0].Role != gw.RoleSystem {
		startIdx = 0
	}

	nonSystemCount := len(messages) - startIdx
	summarizeCount := int(float64(nonSystemCount) * fraction)
	if summarizeCount < 2 {
		return
	}

	endIdx := startIdx + summarizeCount

	m.emitter.Emit(Event{
		Type:      EventCompactionTriggered,
		SessionID: m.sessionID,
		Timestamp: time.Now(),
		Data: map[string]interface{}{
			"tier":            string(tier),
			"message_count":   len(messages),
			"summarize_count": summarizeCount,
		},
	})

	// Build summary via LLM call
	toSummarize := messages[startIdx:endIdx]
	summaryText, err := m.generateSummary(ctx, toSummarize)
	if err != nil {
		logger.WithFields("session_id", m.sessionID, "error", err.Error()).
			Warn("monitor: summarization failed")
		m.emitter.Emit(Event{
			Type:      EventCompactionFailed,
			SessionID: m.sessionID,
			Timestamp: time.Now(),
			Error:     err.Error(),
			Data: map[string]interface{}{
				"tier": string(tier),
			},
		})
		return
	}

	freedTokens := EstimateTokens(toSummarize)
	formattedSummary := fmt.Sprintf("[Context summary (%s compaction)]\n%s", tier, summaryText)

	req := CompactRequest{
		ReplaceStart: startIdx,
		ReplaceEnd:   endIdx,
		SummaryMessage: gw.Message{
			Role:    gw.RoleSystem,
			Content: []gw.ContentPart{{Type: "text", Text: strPtr(formattedSummary)}},
		},
		Tier:        tier,
		FreedTokens: freedTokens,
	}

	select {
	case m.compactCh <- req:
		m.mu.Lock()
		m.summaryStack = append(m.summaryStack, ContextSummary{
			Tier:        tier,
			Content:     formattedSummary,
			FreedTokens: freedTokens,
			CreatedAt:   time.Now(),
		})
		m.mu.Unlock()
	default:
		logger.WithFields("session_id", m.sessionID).
			Warn("monitor: compact channel full, skipping summarization")
	}
}

// generateSummary calls an LLM to summarize a block of messages.
func (m *Monitor) generateSummary(ctx context.Context, messages []gw.Message) (string, error) {
	// Build a transcript of the messages to summarize
	var transcript strings.Builder
	for _, msg := range messages {
		role := string(msg.Role)
		for _, part := range msg.Content {
			if part.Text != nil {
				transcript.WriteString(fmt.Sprintf("[%s]: %s\n", role, *part.Text))
			}
		}
		for _, tc := range msg.ToolCalls {
			transcript.WriteString(fmt.Sprintf("[tool_call %s]: %s(%s)\n", tc.ID, tc.Function.Name, truncateString(tc.Function.Arguments, 200)))
		}
		if msg.ToolCallID != "" {
			for _, part := range msg.Content {
				if part.Text != nil {
					transcript.WriteString(fmt.Sprintf("[tool_result %s]: %s\n", msg.ToolCallID, truncateString(*part.Text, 500)))
				}
			}
		}
	}

	summaryPrompt := fmt.Sprintf(`Summarize the following conversation excerpt concisely, preserving all important facts, decisions, tool results, and context needed for continuing the conversation. Focus on what was done, what was decided, and any important outputs.

Conversation:
%s

Summary:`, transcript.String())

	// Use the summarization model
	model := m.config.SummarizationModel
	if model == "" {
		model = "gpt-4o-mini"
	}

	provider, _, err := m.engine.ResolveProvider(ctx, model)
	if err != nil {
		return "", fmt.Errorf("failed to resolve summarization model %s: %w", model, err)
	}

	req := gw.ChatCompletionRequest{
		Model: model,
		Messages: []gw.Message{
			{
				Role:    gw.RoleUser,
				Content: []gw.ContentPart{{Type: "text", Text: strPtr(summaryPrompt)}},
			},
		},
		Sampling: gw.SamplingParams{
			Temperature: 0.3,
			MaxTokens:   1000,
		},
	}

	resp, err := provider.Chat(ctx, req)
	if err != nil {
		return "", fmt.Errorf("summarization LLM call failed: %w", err)
	}

	if len(resp.Choices) == 0 || len(resp.Choices[0].Message.Content) == 0 {
		return "", fmt.Errorf("summarization produced no output")
	}

	if resp.Choices[0].Message.Content[0].Text != nil {
		return *resp.Choices[0].Message.Content[0].Text, nil
	}

	return "", fmt.Errorf("summarization produced no text output")
}

// SummaryStack returns a copy of the current summary history.
func (m *Monitor) SummaryStack() []ContextSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make([]ContextSummary, len(m.summaryStack))
	copy(result, m.summaryStack)
	return result
}
