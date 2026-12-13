package eval_runner

import (
	"strings"

	"github.com/everstacklabs/everstack/internal/evaluations"
)

func effectiveScorerType(cfg ScoreConfig) string {
	return (evaluations.ScorerSpec{
		Declared: cfg.ScorerType, Language: cfg.ScorerLanguage, HasCode: cfg.ScorerCode != "",
		HasDag: evaluations.HasDefinition(cfg.DagDefinition), HasJudge: cfg.EvalPrompt != "" || len(cfg.Messages) > 0,
	}).Kind(cfg.DataType)
}

func effectiveOutputType(cfg ScoreConfig) string {
	return evaluations.OutputType(cfg.DataType, cfg.OutputType, len(cfg.ChoiceScores) > 0, effectiveScorerType(cfg) == "manual")
}

// choiceScoreFor maps a judge's chosen label to its configured 0..1 score,
// matching case-insensitively and trimming whitespace.
func choiceScoreFor(choices []ScoreConfigChoice, choice string) (float64, bool) {
	target := strings.TrimSpace(strings.ToLower(choice))
	for _, c := range choices {
		if strings.TrimSpace(strings.ToLower(c.Choice)) == target {
			return c.Score, true
		}
	}
	return 0, false
}
