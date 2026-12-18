// Package evaluations contains the score contracts shared by execution,
// projections and human review. It has no database or transport dependencies.
package evaluations

import (
	"bytes"
	"strings"
)

// ChoiceScore is a named grade with a numeric value. Capturing the mapping
// with an answer lets us interpret a human grade after the scorer is edited.
type ChoiceScore struct {
	Choice string  `json:"choice"`
	Score  float64 `json:"score"`
}

// ScorerSpec contains only the facts needed to interpret legacy scorers.
// Review and reporting can determine the type without loading code or prompts.
type ScorerSpec struct {
	Declared string `db:"scorer_type"`
	Language string `db:"scorer_language"`
	HasCode  bool   `db:"has_code"`
	HasJudge bool   `db:"has_judge"`
	HasDag   bool   `db:"has_dag"`
}

func (s ScorerSpec) Kind(dataType string) string {
	switch {
	case s.Declared != "":
		return strings.ToLower(s.Declared)
	case strings.HasPrefix(strings.ToLower(dataType), "builtin_"):
		return "builtin"
	case s.HasCode && s.Language != "":
		return strings.ToLower(s.Language)
	case s.HasDag:
		return "dag"
	case s.HasJudge:
		return "llm_judge"
	default:
		return "manual"
	}
}

// HasDefinition recognizes empty JSON arrays and objects as absent.
func HasDefinition(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	switch string(raw) {
	case "", "{}", "[]", "null":
		return false
	}
	return true
}

// OutputType normalizes old data_type-only definitions. Deterministic
// checks have fixed return types. The early configuration migration set
// output_type to numeric even for checks that always return booleans.
func OutputType(dataType, declared string, choices, manual bool) string {
	dt := strings.ToLower(dataType)
	if strings.HasPrefix(dt, "builtin_") {
		switch dt {
		case "builtin_levenshtein", "builtin_tool_correctness", "builtin_tool_correctness_ordered":
			return "numeric"
		default:
			return "boolean"
		}
	}
	if declared != "" {
		return strings.ToLower(declared)
	}
	if choices {
		return "choice"
	}
	if dt == "boolean" || manual && dt == "categorical" {
		return dt
	}
	return "numeric"
}
