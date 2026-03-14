package autoscorer

import (
	"context"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/telemetry/scores"
)

// Pipeline orchestrates all registered scorers and persists their output.
// It runs asynchronously after each turn to avoid blocking the agent loop.
type Pipeline struct {
	scorers  []Scorer
	recorder ScoreRecorder
}

// NewPipeline creates a scoring pipeline with the given scorers and recorder.
func NewPipeline(recorder ScoreRecorder, scorers ...Scorer) *Pipeline {
	return &Pipeline{
		scorers:  scorers,
		recorder: recorder,
	}
}

// DefaultPipeline creates a pipeline with all built-in heuristic scorers.
// The PolicyComplianceScorer uses built-in PII patterns unless a custom config is provided.
func DefaultPipeline(recorder ScoreRecorder, policyConfig *PolicyConfig) *Pipeline {
	scorerList := []Scorer{
		&ToolQualityScorer{},
		&TaskCompletionScorer{},
		&LoopHealthScorer{},
		&SandboxHygieneScorer{},
	}

	if policyConfig != nil {
		scorerList = append(scorerList, NewPolicyComplianceScorer(*policyConfig))
	} else {
		// Use built-in PII patterns as default
		scorerList = append(scorerList, NewPolicyComplianceScorer(PolicyConfig{
			BlockedPatterns: BuiltInPolicyPatterns(),
		}))
	}

	return NewPipeline(recorder, scorerList...)
}

// ScoreTurn runs all scorers against the given turn context and persists results.
// This method is safe to call from a goroutine — it creates its own timeout context.
func (p *Pipeline) ScoreTurn(parentCtx context.Context, tc *TurnContext) {
	if p == nil || p.recorder == nil {
		return
	}

	// Use a dedicated context with timeout so scoring doesn't hang
	ctx, cancel := context.WithTimeout(parentCtx, 10*time.Second)
	defer cancel()

	var allScores []*scores.Score
	for _, scorer := range p.scorers {
		results := scorer.Score(ctx, tc)
		allScores = append(allScores, results...)
	}

	if len(allScores) == 0 {
		return
	}

	// Enrich scores with context that individual scorers don't set:
	// - ObservationID = AgentID (so dashboard can filter by agent)
	// - Environment = TenantID (so dashboard can filter by tenant)
	// - Metadata with session_id (so we can count unique sessions)
	for _, s := range allScores {
		if s.ObservationID == "" && tc.AgentID != "" {
			s.ObservationID = tc.AgentID
		}
		if s.Environment == "" && tc.TenantID != "" {
			s.Environment = tc.TenantID
		}
		if tc.SessionID != "" {
			if s.Metadata == nil {
				s.Metadata = make(map[string]interface{})
			}
			s.Metadata["session_id"] = tc.SessionID
		}
	}

	if err := p.recorder.RecordBatch(ctx, allScores); err != nil {
		logger.WithFields(
			"trace_id", tc.TraceID,
			"session_id", tc.SessionID,
			"turn_number", tc.TurnNumber,
			"score_count", len(allScores),
			"error", err.Error(),
		).Warn("autoscorer: failed to persist scores")
		return
	}

	logger.WithFields(
		"trace_id", tc.TraceID,
		"session_id", tc.SessionID,
		"turn_number", tc.TurnNumber,
		"score_count", len(allScores),
	).Debug("autoscorer: scores persisted")
}

// ScoreTurnAsync runs ScoreTurn in a background goroutine.
// This is the primary integration point — called from loop.go at turn end.
func (p *Pipeline) ScoreTurnAsync(tc *TurnContext) {
	if p == nil {
		return
	}
	go func() {
		// Use a detached context so scoring survives turn context cancellation
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		p.ScoreTurn(ctx, tc)
	}()
}
