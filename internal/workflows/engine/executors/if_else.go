package executors

import (
	"context"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

// IfElseExecutor handles conditional branching (true/false paths).
type IfElseExecutor struct{}

func (e *IfElseExecutor) NodeType() string { return "ifElse" }

func (e *IfElseExecutor) Execute(ctx context.Context, node *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	conditionType := node.GetConfigString("conditionType")
	if conditionType == "" {
		conditionType = "expression"
	}

	expression := node.GetConfigString("conditionExpression")

	var result bool

	switch conditionType {
	case "compare":
		var err error
		result, err = condition(ec, node.Config)
		if err != nil {
			return engine.NodeResult{Error: err}
		}
		expression = node.GetConfigString("source")
	case "jsonpath":
		path := strings.TrimSpace(expression)
		if !strings.HasPrefix(path, "$.") && !strings.HasPrefix(path, "$[") {
			return fail("JSON path must start with $. or $[")
		}
		value, found := ec.Lookup("$input"+path[1:], nil)
		result = found && value != nil && engine.Text(value) != "" && engine.Text(value) != "false" && engine.Text(value) != "0"
	case "header":
		key, value, contains := strings.Cut(expression, " contains ")
		for k, v := range ec.Metadata {
			if strings.EqualFold(k, strings.TrimSpace(key)) {
				result = !contains || strings.Contains(v, strings.TrimSpace(value))
				break
			}
		}
	case "expression":
		result = evaluateExpression(expression, ec)
	case "hasResponse":
		result = ec.Response != nil
	case "cacheHit":
		result = ec.CacheHit
	case "authenticated":
		result = ec.Authenticated
	case "variableEquals":
		// Format: "variableName == value"
		result = evaluateExpression(expression, ec)
	default:
		logger.WithFields("conditionType", conditionType).Warn("ifElse executor: unknown condition type")
		result = false
	}

	ec.ConditionResult = result
	ec.SetNodeData("condition_type", conditionType)
	ec.SetNodeData("expression", expression)
	ec.SetNodeData("result", fmt.Sprintf("%v", result))

	output := map[string]interface{}{
		"condition_type": conditionType,
		"expression":     expression,
		"result":         result,
	}

	if result {
		return engine.NodeResult{NextHandle: "true", Output: output}
	}
	return engine.NodeResult{NextHandle: "false", Output: output}
}

// evaluateExpression evaluates a simple expression against the execution context.
// Supports: "variable == value", "variable != value", "variable contains value",
// "variable exists", "response.status == 200"
func evaluateExpression(expr string, ec *engine.ExecutionContext) bool {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return false
	}

	// Check for operators
	if strings.HasSuffix(expr, " exists") {
		name := strings.TrimSpace(strings.TrimSuffix(expr, " exists"))
		if strings.HasPrefix(name, "$") {
			_, found := ec.Lookup(name, nil)
			return found
		}
		_, found := ec.GetVariable(name)
		return found
	}
	operators := []struct {
		op   string
		eval func(left, right string) bool
	}{
		{"!==", func(l, r string) bool { return l != r }},
		{"===", func(l, r string) bool { return l == r }},
		{"!=", func(l, r string) bool { return l != r }},
		{"==", func(l, r string) bool { return l == r }},
		{">=", func(l, r string) bool { ok, _ := compare(l, true, "gte", r); return ok }},
		{"<=", func(l, r string) bool { ok, _ := compare(l, true, "lte", r); return ok }},
		{">", func(l, r string) bool { ok, _ := compare(l, true, "gt", r); return ok }},
		{"<", func(l, r string) bool { ok, _ := compare(l, true, "lt", r); return ok }},
		{"contains", func(l, r string) bool { return strings.Contains(l, r) }},
	}

	for _, op := range operators {
		parts := strings.SplitN(expr, op.op, 2)
		if len(parts) == 2 {
			left := resolveValue(strings.TrimSpace(parts[0]), ec)
			right := strings.TrimSpace(parts[1])
			if strings.HasPrefix(right, "$") {
				right = resolveValue(right, ec)
			}
			// Strip quotes from right side
			right = strings.Trim(right, `"'`)
			return op.eval(left, right)
		}
	}

	// Treat as a variable name -- truthy if non-empty
	val := resolveValue(expr, ec)
	return val != "" && val != "false" && val != "0"
}

// resolveValue resolves a reference to a value from the execution context.
func resolveValue(ref string, ec *engine.ExecutionContext) string {
	ref = strings.TrimSpace(ref)

	// Try ledger expression resolver for $ prefixed references
	if strings.HasPrefix(ref, "$") && ec.Ledger != nil {
		resolved := ec.Ledger.Resolve(ref, ec)
		if resolved != ref {
			return resolved
		}
	}

	// Check execution context variables
	if v, ok := ec.GetVariable(ref); ok {
		return fmt.Sprintf("%v", v)
	}

	// Check metadata
	if strings.HasPrefix(ref, "meta.") {
		key := strings.TrimPrefix(ref, "meta.")
		if v, ok := ec.Metadata[key]; ok {
			return v
		}
	}

	// Check special variables
	switch ref {
	case "response.content":
		return ec.LastAssistantContent()
	case "authenticated":
		if ec.Authenticated {
			return "true"
		}
		return "false"
	case "cacheHit":
		if ec.CacheHit {
			return "true"
		}
		return "false"
	}

	return ref // Return as literal
}
