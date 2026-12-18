package eval_runner

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// ScoreInput carries the already-parsed values a set of scorers evaluate.
// Callers parse the raw JSON (input/output/expected/metadata) and, if RAG
// retrieval is configured, resolve the retrieved context before calling
// ScoreOutput — keeping the dispatch itself free of run/item coupling.
type ScoreInput struct {
	Input            interface{}
	Output           interface{}
	ExpectedOutput   interface{}
	Metadata         interface{}
	RetrievedContext string
}

// ScoreOutputByConfigIDs loads the given score configs (scoped to tenantID)
// and dispatches them against a single output. It is the entry point used by
// the synchronous EvalService.ScoreOutput RPC — loading is tenant-scoped in
// loadScoreConfigs so a caller can never score against another tenant's
// configs. namespace scopes any sandbox execution (pass a synthetic id such
// as "playground-<uuid>").
func (r *Runner) ScoreOutputByConfigIDs(ctx context.Context, tenantID, namespace string, in ScoreInput, configIDs []string) (map[string]interface{}, error) {
	configs, err := r.loadScoreConfigs(ctx, tenantID, configIDs)
	if err != nil {
		return nil, err
	}
	if len(configs) != len(configIDs) {
		return nil, invalidEvaluation("each selected scorer must be active and unique")
	}
	return r.ScorePreview(ctx, tenantID, namespace, in, configs), nil
}

// ScorePreview owns the temporary sandbox for one interactive request.
// Both saved scorers and unsaved drafts use this lifetime. A dataset or
// traffic batch instead shares its sandbox across all rows.
func (r *Runner) ScorePreview(ctx context.Context, tenantID, namespace string, in ScoreInput, configs []ScoreConfig) map[string]any {
	defer r.cleanupScorers(ctx, namespace, configs)
	return r.ScoreOutput(ctx, tenantID, namespace, in, configs)
}

// ScoreOutput runs the given score configs against a single output and returns
// a map of score name -> value, plus "<name>_reason" and "<name>_error" keys,
// matching the shape written into eval_run_items.scores.
//
// namespace scopes any sandbox execution: the background eval-run path passes
// the run ID; synchronous callers (e.g. the playground ScoreOutput RPC) pass a
// synthetic id such as "playground-<uuid>". This is the single scorer-dispatch
// implementation shared by the background runner (processItem) and the
// synchronous EvalService.ScoreOutput RPC — do not fork it.
func (r *Runner) ScoreOutput(ctx context.Context, tenantID, namespace string, in ScoreInput, configs []ScoreConfig) map[string]interface{} {
	scores := map[string]interface{}{}
	if len(configs) == 0 {
		return scores
	}

	for _, cfg := range configs {
		result, scorerErr := r.score(ctx, tenantID, namespace, in, cfg)
		if scorerErr != nil {
			logger.WithFields("scorer_id", cfg.ID).Warn("evaluation scorer failed")
			scores[cfg.Name+"_error"] = scorerErr.Error()
			continue
		}
		scores[cfg.Name] = result.Value
		if result.Reason != "" {
			scores[cfg.Name+"_reason"] = result.Reason
		}
	}
	return scores
}

func (r *Runner) cleanupScorers(ctx context.Context, namespace string, configs []ScoreConfig) {
	if r.sandboxScorer == nil || namespace == "" {
		return
	}
	// Prefix cleanup enumerates the backend to include any orphaned
	// containers. Only a code scorer can have provisioned one.
	for _, cfg := range configs {
		if cfg.UseSandbox && cfg.ScorerCode != "" {
			r.sandboxScorer.DestroyRunSandboxes(context.WithoutCancel(ctx), namespace)
			return
		}
	}
}

func ValidateAutomatedScorer(cfg ScoreConfig) error {
	if strings.TrimSpace(cfg.Name) == "" || strings.HasSuffix(cfg.Name, "_error") || strings.HasSuffix(cfg.Name, "_reason") {
		return fmt.Errorf("give the scorer a name that does not end in _error or _reason")
	}
	switch effectiveScorerType(cfg) {
	case "builtin":
		key := strings.ToLower(cfg.DataType)
		if builtinScorers[key] == nil {
			return fmt.Errorf("unknown built-in scorer")
		}
		var params map[string]any
		if cfg.EvalPrompt != "" && json.Unmarshal([]byte(cfg.EvalPrompt), &params) != nil {
			return fmt.Errorf("built-in parameters must be a JSON object")
		}
		text := func(k string) string { v, _ := params[k].(string); return v }
		switch key {
		case "builtin_contains":
			if text("needle") == "" {
				return fmt.Errorf("provide the substring to look for")
			}
		case "builtin_regex_match":
			if _, err := regexp.Compile(text("pattern")); text("pattern") == "" || err != nil {
				return fmt.Errorf("provide a valid regular expression")
			}
		case "builtin_length_budget":
			if n, ok := paramFloat(params, "max_chars"); !ok || n < 1 || math.Trunc(n) != n {
				return fmt.Errorf("provide a positive character limit")
			}
		case "builtin_format_adherence":
			if text("prefix") == "" && text("suffix") == "" {
				return fmt.Errorf("provide a prefix or suffix")
			}
		case "builtin_schema_conformance":
			if _, ok := params["schema"].(map[string]any); !ok {
				return fmt.Errorf("provide a schema object")
			}
		}
	case "python", "javascript", "typescript", "js", "ts":
		if !cfg.UseSandbox {
			return fmt.Errorf("unsandboxed code scorers are disabled on this server. Enable isolation for %q", cfg.Name)
		}
		if strings.TrimSpace(cfg.ScorerCode) == "" {
			return fmt.Errorf("provide scorer code")
		}
	case "dag":
		return ValidateDagDefinition(cfg.DagDefinition)
	case "llm_judge":
		if strings.TrimSpace(cfg.EvalPrompt) == "" && len(cfg.Messages) == 0 {
			return fmt.Errorf("provide judge instructions")
		}
		if effectiveOutputType(cfg) == "choice" {
			if len(cfg.ChoiceScores) < 2 {
				return fmt.Errorf("provide at least two choices")
			}
			seen := map[string]bool{}
			for _, c := range cfg.ChoiceScores {
				key := strings.ToLower(strings.TrimSpace(c.Choice))
				if key == "" || seen[key] || c.Score < 0 || c.Score > 1 || math.IsNaN(c.Score) {
					return fmt.Errorf("choices need distinct names and scores from 0 to 1")
				}
				seen[key] = true
			}
		}
	case "manual":
		return fmt.Errorf("%q requires human review", cfg.Name)
	default:
		return fmt.Errorf("unsupported scorer type for %q", cfg.Name)
	}
	return nil
}

// score is the sole dispatch path for live traffic, experiments and previews.
// Only executable code needs an isolated runtime. Judges use the same message
// builder and tenant-scoped gateway call for legacy prompts and new templates.
func (r *Runner) score(ctx context.Context, tenantID, namespace string, in ScoreInput, cfg ScoreConfig) (*ScoreResult, error) {
	if err := ValidateAutomatedScorer(cfg); err != nil {
		return nil, err
	}
	switch kind := effectiveScorerType(cfg); kind {
	case "builtin":
		result, _, err := runBuiltinScorer(ctx, cfg, in.Input, in.Output, in.ExpectedOutput, in.Metadata, in.RetrievedContext)
		return result, err
	case "dag":
		return r.runDagScorer(contextkeys.WithTenantID(ctx, tenantID), cfg, in.Input, in.Output, in.ExpectedOutput)
	case "llm_judge":
		return r.runScorer(contextkeys.WithTenantID(ctx, tenantID), tenantID, cfg, in.Input, in.Output, in.ExpectedOutput, in.Metadata, in.RetrievedContext)
	default:
		if r.sandboxScorer == nil {
			return nil, fmt.Errorf("code scorer %q requires sandbox isolation but the sandbox manager is unavailable", cfg.Name)
		}
		cfg.ScorerLanguage = kind
		return r.sandboxScorer.ScoreInSandbox(ctx, namespace, tenantID, cfg, CodeScorerInput{
			Input: in.Input, Output: in.Output, ExpectedOutput: in.ExpectedOutput, Context: in.RetrievedContext, Metadata: in.Metadata,
		})
	}
}
