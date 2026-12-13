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

	if value, ok := ec.Lookup(expr, nil); ok {
		return Text(value)
	}
	for _, prefix := range []string{"$prev.", "$node.", "$label.", "$var.", "$meta.", "$input.", "$input[", "$item.", "$run."} {
		if strings.HasPrefix(expr, prefix) {
			return ""
		}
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
	result, _ := l.interpolate(template, ec, nil, false)
	return result
}

func (l *ExecutionLedger) interpolate(template string, ec *ExecutionContext, item *ItemScope, strict bool) (string, error) {
	if l == nil || !strings.Contains(template, "{{") {
		return template, nil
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
			if v, ok := ec.Lookup(expr, item); ok {
				replacement = Text(v)
			} else if strict {
				return "", fmt.Errorf("no value for %s", expr)
			} else {
				replacement = l.Resolve(expr, ec)
			}
		} else if v, ok := ec.GetVariable(expr); ok {
			// Legacy: try ec.Variables, then ec.Metadata
			replacement = Text(v)
		} else if strings.HasPrefix(expr, "meta.") {
			replacement = ec.Metadata[strings.TrimPrefix(expr, "meta.")]
		}

		if strict && out.Len()+start+len(replacement) > 1<<20 {
			return "", fmt.Errorf("mapped text exceeds 1 MiB")
		}
		out.WriteString(rest[:start])
		out.WriteString(replacement)
		rest = rest[end+2:]
	}
	out.WriteString(rest)

	return out.String(), nil
}
