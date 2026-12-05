package engine

import (
	"fmt"
	"strings"
)

// Resolve resolves a ledger expression to a string value.
//
// Supported expressions:
//
//	$prev.{field}          — Previous node's output field (e.g., $prev.content)
//	$prev.data.{field}     — Alias for $prev.{field}
//	$node.{nodeID}.{field} — Specific node's output by ID
//	$label.{Label}.{field} — Specific node's output by label
//	$var.{name}            — Legacy variable from ec.Variables
//	$input                 — Original user input text
//	$meta.{key}            — Execution metadata value
func (l *ExecutionLedger) Resolve(expr string, ec *ExecutionContext) string {
	if l == nil || expr == "" {
		return expr
	}

	expr = strings.TrimSpace(expr)

	switch {
	case expr == "$input":
		return ec.OriginalUserInput()

	case strings.HasPrefix(expr, "$prev.data."):
		field := expr[len("$prev.data."):]
		if prev := l.Previous(); prev != nil {
			return prev.GetString(field)
		}
		return ""

	case strings.HasPrefix(expr, "$prev."):
		field := expr[len("$prev."):]
		if prev := l.Previous(); prev != nil {
			return prev.GetString(field)
		}
		return ""

	case strings.HasPrefix(expr, "$node."):
		// $node.{nodeID}.{field}
		rest := expr[len("$node."):]
		dotIdx := strings.Index(rest, ".")
		if dotIdx < 0 {
			return ""
		}
		nodeID := rest[:dotIdx]
		field := rest[dotIdx+1:]
		if output := l.Get(nodeID); output != nil {
			return output.GetString(field)
		}
		return ""

	case strings.HasPrefix(expr, "$label."):
		// $label.{Label}.{field}
		rest := expr[len("$label."):]
		dotIdx := strings.Index(rest, ".")
		if dotIdx < 0 {
			return ""
		}
		label := rest[:dotIdx]
		field := rest[dotIdx+1:]
		if output := l.GetByLabel(label); output != nil {
			return output.GetString(field)
		}
		return ""

	case strings.HasPrefix(expr, "$var."):
		varName := expr[len("$var."):]
		if v, ok := ec.GetVariable(varName); ok {
			return fmt.Sprintf("%v", v)
		}
		return ""

	case strings.HasPrefix(expr, "$meta."):
		key := expr[len("$meta."):]
		if v, ok := ec.Metadata[key]; ok {
			return v
		}
		return ""
	}

	return expr
}

// InterpolateTemplate replaces all {{expression}} patterns in a template string.
// It first tries ledger expressions (those starting with $), then falls back to
// legacy variable interpolation for backward compatibility.
//
// It makes a single left-to-right pass. An unresolved tag is kept verbatim and
// skipped, and the text a tag resolves to is written out without being scanned
// again. Rescanning never terminated on an unresolved tag (one workflow could
// pin a gateway CPU forever), and it let resolved values such as user input or
// an HTTP response inject further template expressions.
func (l *ExecutionLedger) InterpolateTemplate(template string, ec *ExecutionContext) string {
	if l == nil || !strings.Contains(template, "{{") {
		return template
	}

	var out strings.Builder
	out.Grow(len(template))
	rest := template
	for {
		start := strings.Index(rest, "{{")
		if start < 0 {
			break
		}
		end := strings.Index(rest[start:], "}}")
		if end < 0 {
			break
		}
		end += start

		expr := strings.TrimSpace(rest[start+2 : end])
		replacement := rest[start : end+2] // kept verbatim when unresolved
		if strings.HasPrefix(expr, "$") {
			replacement = l.Resolve(expr, ec)
		} else if v, ok := ec.GetVariable(expr); ok {
			// Legacy: try ec.Variables, then ec.Metadata
			replacement = fmt.Sprintf("%v", v)
		} else if strings.HasPrefix(expr, "meta.") {
			replacement = ec.Metadata[strings.TrimPrefix(expr, "meta.")]
		}

		out.WriteString(rest[:start])
		out.WriteString(replacement)
		rest = rest[end+2:]
	}
	out.WriteString(rest)

	return out.String()
}
