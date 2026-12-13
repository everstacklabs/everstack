package eval_runner

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/evaluations"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	traces "github.com/everstacklabs/everstack/internal/query/handlers/traces"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/everstacklabs/everstack/internal/telemetry/scores"
)

// Sampling runner — the loop that makes online eval actually work.
//
// Polls sampling_eval_rules, finds rules due to run (last_run_at + interval
// has elapsed), pulls recent traces from otel_traces matching the rule's
// filter_predicate, applies sample_rate via stable hash so the same trace is
// either consistently sampled or consistently skipped across replays, runs
// each scorer config against each sampled trace, and writes the resulting
// scores via the existing scores.Recorder so they show up in
// /observability/traces, sampling dashboards, and the CI gate.
//
// Multi-replica safe: holds a pg advisory lock so only one replica drives
// the loop at a time. Failed runs are recorded on the rule (last_run_error)
// and retried on the next tick.

// SamplingRunSummary is what a single rule execution returns. Surfaced via
// the RunSamplingEvalRuleNow gRPC handler.
type SamplingRunSummary struct {
	TracesMatched  int
	TracesSampled  int
	ScoresRecorded int
	ErrorMessage   string
}

// SetScoreRecorder lets the runner write to otel_trace_scores. Optional
// because the existing dataset-driven eval runs write to eval_run_items
// instead; sampling rules specifically need the trace-score sink. Call
// from start_api after the recorder is built.
func (r *Runner) SetScoreRecorder(rec *scores.Recorder) {
	r.depsMu.Lock()
	defer r.depsMu.Unlock()
	r.scoreRecorder = rec
}

// ExecuteSamplingRule is shared by the manual action and scheduler. A bounded,
// per-rule lease excludes concurrent triggers without holding a database
// connection open during model calls. The score batch is atomic per trace.
func (r *Runner) ExecuteSamplingRule(ctx context.Context, tenant, ruleID string) (summary *SamplingRunSummary, runErr error) {
	summary = &SamplingRunSummary{}
	if tenant == "" || ruleID == "" {
		return summary, invalidEvaluation("provide a live evaluation")
	}
	ctx = contextkeys.WithTenantID(ctx, tenant)
	if retention.Enabled(ctx) {
		return summary, retention.ErrContentPersistence
	}
	if !r.tenantGate.active(ctx, tenant) {
		return summary, invalidEvaluation("this workspace is paused")
	}
	r.depsMu.RLock()
	recorder := r.scoreRecorder
	r.depsMu.RUnlock()
	if r.chConn == nil || recorder == nil {
		return summary, ErrTrafficUnavailable
	}
	if r.db == nil {
		return summary, errors.New("missing evaluation database")
	}
	token := uuid.NewString()
	var rule SamplingEvalRuleRecord
	err := r.db.GetContext(ctx, &rule, `UPDATE sampling_eval_rules
        SET claim_token=$3,claim_until=now()+interval '3 minutes'
        WHERE id=$1 AND tenant_id=$2 AND enabled AND (claim_until IS NULL OR claim_until<now())
        RETURNING `+samplingEvalRuleColumns, ruleID, tenant, token)
	if errors.Is(err, sql.ErrNoRows) {
		rec, getErr := GetSamplingEvalRule(ctx, r.db, ruleID, tenant)
		if getErr != nil {
			return summary, getErr
		}
		if !rec.Enabled {
			return summary, invalidEvaluation("resume this live evaluation before running it")
		}
		return summary, ErrSamplingBusy
	}
	if err != nil {
		return summary, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var checkpoint traces.TrafficSample
	defer func() {
		// Preserve the last successful cursor on empty and failed scans. Use
		// a detached deadline so a closed browser cannot strand the claim.
		finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		if runErr != nil && summary.ErrorMessage == "" {
			summary.ErrorMessage = "Could not finish sampling. Check the trace store and try again."
			if errors.Is(runErr, ErrInvalidEvaluation) {
				summary.ErrorMessage = runErr.Error()
			}
			if ctx.Err() != nil {
				summary.ErrorMessage = "Sampling stopped early. Run again to continue from the last saved trace."
			}
		}
		var at any
		if !checkpoint.At.IsZero() {
			at = checkpoint.At
		}
		result, err := r.db.ExecContext(finish, `UPDATE sampling_eval_rules
            SET last_run_at=now(),last_run_trace_count=$4,last_run_matched=$5,last_run_scores=$6,last_run_error=$7,
                last_processed_trace_at=COALESCE($8::timestamptz,last_processed_trace_at),
                last_processed_trace_id=CASE WHEN $8::timestamptz IS NULL THEN last_processed_trace_id ELSE $9 END,
                claim_until=NULL,claim_token=NULL WHERE id=$1 AND tenant_id=$2 AND claim_token=$3`,
			ruleID, tenant, token, summary.TracesSampled, summary.TracesMatched, summary.ScoresRecorded, summary.ErrorMessage, at, checkpoint.ID)
		if err == nil {
			if n, _ := result.RowsAffected(); n != 1 {
				err = ErrEvaluationChanged
			}
		}
		if err != nil {
			summary.ErrorMessage = "Could not save the sampling checkpoint. Check recorded scores before retrying."
			runErr = errors.Join(runErr, err)
		}
	}()
	configs, err := rule.validate(ctx, r.db)
	if err != nil {
		return summary, err
	}
	filter, err := traces.ParseTrafficFilter(rule.FilterPredicate)
	if err != nil {
		return summary, err
	}
	start := time.Now().UTC().Add(-time.Duration(rule.LookbackSeconds) * time.Second)
	cohort, err := traces.TrafficSamples(ctx, r.chConn, tenant, filter, start, rule.LastProcessedTraceAt.Time, rule.LastProcessedTraceID)
	if err != nil {
		return summary, err
	}
	written, err := r.recordedSamples(ctx, tenant, ruleID, cohort)
	if err != nil {
		return summary, err
	}
	namespace := "sampling-" + token
	defer r.CleanupScorers(ctx, namespace)
	for _, sample := range cohort {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		if written[sample.ID] {
			checkpoint = sample
			continue
		}
		summary.TracesMatched++
		if !stableSample(rule.ID, sample.ID, rule.SampleRate) {
			checkpoint = sample
			continue
		}
		if !r.tenantGate.active(ctx, tenant) {
			return summary, invalidEvaluation("this workspace is paused")
		}
		var active bool
		if err := r.db.GetContext(ctx, &active, `SELECT EXISTS(SELECT 1 FROM sampling_eval_rules WHERE id=$1 AND tenant_id=$2 AND claim_token=$3 AND enabled AND claim_until>now())`, ruleID, tenant, token); err != nil {
			return summary, err
		}
		if !active {
			return summary, nil
		}
		summary.TracesSampled++
		in := trafficScoreInput(sample)
		batch := make([]*scores.Score, 0, len(configs))
		for _, cfg := range configs {
			result, err := r.score(ctx, tenant, namespace, in, cfg)
			if err != nil || result == nil {
				summary.ErrorMessage = fmt.Sprintf("Could not score this trace with %q. Test the scorer and retry.", cfg.Name)
				return summary, errors.New(summary.ErrorMessage)
			}
			score := scoreFromResult(sample.ID, cfg, result, ruleID, sample.Environment)
			if score == nil {
				return summary, invalidEvaluation(fmt.Sprintf("%q returned an unexpected score type", cfg.Name))
			}
			score.Metadata = map[string]any{"sampling_rule_id": ruleID, "sampling_rule_revision": rule.Revision}
			if cfg.PassThreshold != nil {
				score.Metadata["pass_threshold"] = *cfg.PassThreshold
				// Only numeric flags can become live choice reviews. Keep
				// their score mapping, never the judge prompt or code.
				if n, ok := result.Value.(float64); ok && n < *cfg.PassThreshold && effectiveOutputType(cfg) == "choice" {
					score.Metadata["choice_scores"] = cfg.ChoiceScores
				}
			}
			score.TenantID = tenant
			batch = append(batch, score)
		}
		if err := recorder.RecordBatch(ctx, batch); err != nil {
			return summary, err
		}
		summary.ScoresRecorded += len(batch)
		checkpoint = sample
	}
	return summary, nil
}

var ErrTrafficUnavailable = errors.New("live scoring requires a configured ClickHouse trace store")

// The two stores cannot commit atomically. Check previously written batches
// after a crash or a failed checkpoint instead of charging for them again.
func (r *Runner) recordedSamples(ctx context.Context, tenant, ruleID string, cohort []traces.TrafficSample) (map[string]bool, error) {
	if len(cohort) == 0 {
		return nil, nil
	}
	ids := make([]string, len(cohort))
	for i, t := range cohort {
		ids[i] = t.ID
	}
	rows, err := r.chConn.Query(ctx, `SELECT DISTINCT TraceId FROM otel_trace_scores
        WHERE TenantId=? AND TraceId IN (?) AND Source='EVAL' AND JSONExtractString(Metadata,'sampling_rule_id')=?`, tenant, ids, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

// Convert a gateway choices array into the same assistant message shape as
// offline runs. Keep tool calls and genuine structured outputs intact.
func trafficScoreInput(sample traces.TrafficSample) ScoreInput {
	in := ScoreInput{Input: parseMaybeJSON(sample.Input), Output: parseMaybeJSON(sample.Output)}
	switch val := in.Output.(type) {
	case []any:
		if msg := evaluations.CompletionMessage(map[string]any{"choices": val}); msg != nil {
			in.Output = msg
		} else if len(val) > 0 {
			if last, ok := val[len(val)-1].(map[string]any); ok && last["role"] == "assistant" {
				in.Output = last
			}
		}
	case map[string]any:
		if msg := evaluations.CompletionMessage(val); msg != nil {
			in.Output = msg
		}
	}
	if msg, ok := in.Output.(map[string]any); ok && msg["role"] == "assistant" {
		if parts, ok := msg["content"].([]any); ok && len(parts) > 0 {
			var text strings.Builder
			for _, raw := range parts {
				part, _ := raw.(map[string]any)
				s, ok := part["text"].(string)
				if !ok {
					return in
				}
				text.WriteString(s)
			}
			msg["content"] = text.String()
		}
	}
	return in
}

// parseMaybeJSON returns the JSON-parsed value if the string parses,
// otherwise returns the raw string. Scorers downstream handle either.
func parseMaybeJSON(s string) interface{} {
	if s == "" {
		return nil
	}
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		var v interface{}
		if err := json.Unmarshal([]byte(trimmed), &v); err == nil {
			return v
		}
	}
	return s
}

// stableSample maps (ruleID + traceID) → [0, 1) via FNV-32 and returns
// true if the resulting fraction is below the rule's sample_rate. Same
// inputs always produce the same decision, so replaying a tick doesn't
// double-score; rules with overlapping filters get independent samples.
func stableSample(ruleID, traceID string, rate float64) bool {
	if rate >= 1.0 {
		return true
	}
	if rate <= 0 {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(ruleID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(traceID))
	v := float64(h.Sum32()) / float64(^uint32(0))
	return v < rate
}

// scoreFromResult converts a ScoreResult into a scores.Score, picking the
// right value field by data_type. Builtin scorers can return numeric or
// boolean; LLM-judge scorers return whichever matches their cfg.DataType.
func scoreFromResult(traceID string, cfg ScoreConfig, result *ScoreResult, ruleID, env string) *scores.Score {
	dt := strings.ToLower(cfg.DataType)
	// Built-in scorers always report a string-like result data type via
	// data_type prefix "builtin_". They return either bool or float64.
	if strings.HasPrefix(dt, "builtin_") {
		// Treat the value's Go type as the source of truth.
		switch v := result.Value.(type) {
		case bool:
			s := scores.BooleanScore(traceID, cfg.Name, v, scores.ScoreSourceEval)
			s.ConfigID = cfg.ID
			s.Comment = composeComment(result.Reason, ruleID)
			s.Environment = env
			return s
		case float64:
			s := scores.NumericScore(traceID, cfg.Name, v, scores.ScoreSourceEval)
			s.ConfigID = cfg.ID
			s.Comment = composeComment(result.Reason, ruleID)
			s.Environment = env
			return s
		case string:
			s := scores.CategoricalScore(traceID, cfg.Name, v, scores.ScoreSourceEval)
			s.ConfigID = cfg.ID
			s.Comment = composeComment(result.Reason, ruleID)
			s.Environment = env
			return s
		}
		return nil
	}

	// Non-builtin scorers (LLM judge / code): pick the value field by the
	// scorer's OUTPUT type, not data_type. A choice scorer maps its chosen
	// label to a numeric 0..1 score, so it records as numeric.
	switch effectiveOutputType(cfg) {
	case "numeric", "choice":
		var v float64
		switch t := result.Value.(type) {
		case float64:
			v = t
		case int:
			v = float64(t)
		case int64:
			v = float64(t)
		default:
			return nil
		}
		s := scores.NumericScore(traceID, cfg.Name, v, scores.ScoreSourceEval)
		s.ConfigID = cfg.ID
		s.Comment = composeComment(result.Reason, ruleID)
		s.Environment = env
		return s
	case "categorical":
		v, ok := result.Value.(string)
		if !ok {
			return nil
		}
		s := scores.CategoricalScore(traceID, cfg.Name, v, scores.ScoreSourceEval)
		s.ConfigID = cfg.ID
		s.Comment = composeComment(result.Reason, ruleID)
		s.Environment = env
		return s
	case "boolean":
		v, ok := result.Value.(bool)
		if !ok {
			return nil
		}
		s := scores.BooleanScore(traceID, cfg.Name, v, scores.ScoreSourceEval)
		s.ConfigID = cfg.ID
		s.Comment = composeComment(result.Reason, ruleID)
		s.Environment = env
		return s
	}
	return nil
}

func composeComment(reason, ruleID string) string {
	if reason == "" {
		return "sampling rule " + ruleID
	}
	return reason + " · sampling rule " + ruleID
}

// SamplingScheduler is the polling loop that drives ExecuteSamplingRule
// for every due rule. One per process; multi-replica safety via the same
// pg advisory lock pattern the eval Scheduler uses.
type SamplingScheduler struct {
	runner       *Runner
	pollInterval time.Duration
	leaderKey    string
	stopOnce     sync.Once
	stop         chan struct{}
	tenantGate   tenantGate
}

// SetTenantActiveFn installs the check that skips paused tenants. A paused
// tenant's due rule is not executed; its last_run_at is bumped so it drops to
// the back of the LIMIT-bounded due queue instead of starving other tenants.
// last_processed_trace_at is left alone, so traces are picked up on resume.
// nil treats every tenant as active. Safe for concurrent use.
func (s *SamplingScheduler) SetTenantActiveFn(fn func(ctx context.Context, tenantID string) bool) {
	s.tenantGate.set(fn)
}

// skipPausedSamplingRule bumps last_run_at for a rule whose tenant is paused.
func (s *SamplingScheduler) skipPausedSamplingRule(ctx context.Context, tenantID, ruleID string) {
	logger.WithFields("tenant_id", tenantID, "rule_id", ruleID).
		Info("sampling scheduler: tenant paused, skipping rule")
	if _, err := s.runner.db.ExecContext(ctx, `
		UPDATE sampling_eval_rules
		SET last_run_at = NOW()
		WHERE id = $1 AND tenant_id = $2
	`, ruleID, tenantID); err != nil {
		logger.WithFields("tenant_id", tenantID, "rule_id", ruleID).WithError(err).
			Warn("sampling scheduler: bump paused rule")
	}
}

// StartSamplingScheduler boots the polling loop in a goroutine.
// Safe to call when chConn is nil (we just no-op the ticks).
func StartSamplingScheduler(ctx context.Context, runner *Runner) *SamplingScheduler {
	s := &SamplingScheduler{
		runner:       runner,
		pollInterval: 30 * time.Second,
		leaderKey:    "sampling-eval-runner",
		stop:         make(chan struct{}),
	}
	s.SetTenantActiveFn(runner.tenantGate.active)
	go s.run(ctx)
	logger.Info("sampling eval scheduler started")
	return s
}

func (s *SamplingScheduler) run(ctx context.Context) {
	t := time.NewTicker(s.pollInterval)
	defer t.Stop()
	s.tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		case <-t.C:
			s.tick(ctx)
		}
	}
}

func (s *SamplingScheduler) Stop() {
	s.stopOnce.Do(func() { close(s.stop) })
}

type samplingRuleDueRow struct {
	ID       string `db:"id"`
	TenantID string `db:"tenant_id"`
}

func (s *SamplingScheduler) tick(ctx context.Context) {
	if s.runner == nil || s.runner.db == nil {
		return
	}
	// Leader lock — only one replica drives the loop.
	conn, err := s.runner.db.Connx(ctx)
	if err != nil {
		logger.WithError(err).Warn("sampling scheduler: conn")
		return
	}
	defer conn.Close()
	var locked bool
	if err := conn.GetContext(ctx, &locked, `SELECT pg_try_advisory_lock(hashtext($1))`, s.leaderKey); err != nil {
		logger.WithError(err).Warn("sampling scheduler: acquire lock")
		return
	}
	if !locked {
		return
	}
	defer func() {
		if _, err := conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock(hashtext($1))`, s.leaderKey); err != nil {
			logger.WithError(err).Warn("sampling scheduler: release lock")
		}
	}()

	var due []samplingRuleDueRow
	// Due when: enabled, interval > 0, and (last_run_at IS NULL OR
	// last_run_at + interval has elapsed). interval=0 disables auto-runs
	// (manual-only via RunSamplingEvalRuleNow).
	err = s.runner.db.SelectContext(ctx, &due, `
		SELECT id, tenant_id FROM sampling_eval_rules
		WHERE enabled = TRUE
		  AND (claim_until IS NULL OR claim_until < NOW())
          AND interval_seconds > 0
		  AND (last_run_at IS NULL OR last_run_at + (interval_seconds * INTERVAL '1 second') <= NOW())
		ORDER BY COALESCE(last_run_at, to_timestamp(0)) ASC
		LIMIT 200
	`)
	if err != nil {
		if err == sql.ErrNoRows {
			return
		}
		logger.WithError(err).Warn("sampling scheduler: list due")
		return
	}

	for _, r := range due {
		select {
		case <-ctx.Done():
			return
		default:
		}
		if !s.tenantGate.active(ctx, r.TenantID) {
			s.skipPausedSamplingRule(ctx, r.TenantID, r.ID)
			continue
		}
		summary, err := s.runner.ExecuteSamplingRule(ctx, r.TenantID, r.ID)
		if err != nil {
			logger.WithFields(map[string]interface{}{
				"rule_id": r.ID,
				"tenant":  r.TenantID,
				"sampled": summary.TracesSampled,
				"matched": summary.TracesMatched,
				"scores":  summary.ScoresRecorded,
			}).Warn("sampling scheduler: execute rule")
			continue
		}
		logger.WithFields(map[string]interface{}{
			"rule_id": r.ID,
			"tenant":  r.TenantID,
			"matched": summary.TracesMatched,
			"sampled": summary.TracesSampled,
			"scores":  summary.ScoresRecorded,
		}).Info("sampling scheduler: rule tick complete")
	}
}
