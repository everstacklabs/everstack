package engine

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
)

// Text keeps scalar strings intact and renders nested data as JSON. In
// particular, false, zero and an empty string are all present values.
func Text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case nil:
		return "null"
	}
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}
	return fmt.Sprint(v)
}

// ItemScope is local to one array operation. It never overwrites a workflow
// variable or an outer execution's ledger.
type ItemScope struct {
	Value any
	Index int
}

// Lookup resolves the data-only expression language. No arbitrary JavaScript,
// environment access, or re-evaluation of data as expressions.
func (ec *ExecutionContext) Lookup(expr string, item *ItemScope) (any, bool) {
	expr = strings.TrimSpace(expr)
	if ec == nil {
		return nil, false
	}
	root, path, hasPath := strings.Cut(expr, ".")
	if i := strings.IndexByte(root, '['); i >= 0 {
		root, path, hasPath = root[:i], expr[i:], true
	}
	if hasPath && path == "" {
		return nil, false
	}
	var out *NodeOutput
	switch root {
	case "$input":
		return contract.LookupPath(ec.OriginalUserInput(), path)
	case "$item":
		if item != nil {
			return contract.LookupPath(item.Value, path)
		}
	case "$index":
		if item != nil && !hasPath {
			return item.Index, true
		}
	case "$var":
		if hasPath {
			return contract.LookupPath(ec.Variables, path)
		}
	case "$meta":
		if hasPath {
			if v, ok := ec.Metadata[path]; ok {
				return v, true
			}
			key, rest, ok := strings.Cut(path, ".")
			if ok && rest != "" {
				return contract.LookupPath(ec.Metadata[key], rest)
			}
		}
	case "$run":
		switch path {
		case "id":
			return ec.ExecutionID, true
		case "workflowId":
			return ec.WorkflowID, true
		case "startedAt":
			return ec.StartTime.UTC().Format("2006-01-02T15:04:05Z"), true
		case "test":
			return ec.Test != nil, true
		}
	case "$prev":
		out = ec.Ledger.Previous()
		path = strings.TrimPrefix(path, "data.")
	case "$node", "$label":
		var id string
		id, path, _ = strings.Cut(path, ".")
		if root == "$node" {
			out = ec.Ledger.Get(id)
		} else {
			out = ec.Ledger.GetByLabel(id)
		}
	default:
		return nil, false
	}
	if out != nil {
		return contract.LookupPath(out.Data, path)
	}
	return nil, false
}

// MapValue preserves types for an exact expression and uses one-pass string
// interpolation for mixed text. Unlike legacy templates a missing binding
// fails the mapping, so it cannot silently become an empty request argument.
func (ec *ExecutionContext) MapValue(value any, item *ItemScope) (any, error) {
	budget := 1 << 20
	return ec.mapValue(value, item, 0, &budget)
}

func (ec *ExecutionContext) mapValue(value any, item *ItemScope, depth int, budget *int) (any, error) {
	if depth > 32 {
		return nil, fmt.Errorf("mapping exceeds 32 levels")
	}
	// Charge references before building the enclosing object. Otherwise a
	// tiny template can duplicate a large previous output thousands of times
	// before a downstream size check gets a chance to reject it.
	charge := func(v any) (any, error) {
		switch scalar := v.(type) {
		case string:
			*budget -= len(scalar)
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, fmt.Errorf("invalid JSON mapping")
			}
			*budget -= len(b)
		}
		if *budget < 0 {
			return nil, fmt.Errorf("mapped data exceeds 1 MiB")
		}
		return v, nil
	}
	if *budget <= 0 {
		return nil, fmt.Errorf("mapped data exceeds 1 MiB")
	}
	switch x := value.(type) {
	case string:
		trimmed := strings.TrimSpace(x)
		if strings.HasPrefix(trimmed, "{{") && strings.HasSuffix(trimmed, "}}") && strings.Count(trimmed, "{{") == 1 {
			expr := strings.TrimSpace(trimmed[2 : len(trimmed)-2])
			if strings.HasPrefix(expr, "$") {
				if v, ok := ec.Lookup(expr, item); ok {
					return charge(v)
				}
				return nil, fmt.Errorf("no value for %s", expr)
			}
		}
		text, err := ec.Ledger.interpolate(x, ec, item, true)
		if err != nil {
			return nil, err
		}
		return charge(text)
	case map[string]any:
		if len(x) > *budget {
			return nil, fmt.Errorf("mapped data exceeds 1 MiB")
		}
		result := make(map[string]any, len(x))
		for k, v := range x {
			*budget -= len(k) + 1
			mapped, err := ec.mapValue(v, item, depth+1, budget)
			if err != nil {
				return nil, fmt.Errorf("field %q: %w", k, err)
			}
			result[k] = mapped
		}
		return result, nil
	case []any:
		*budget -= len(x)
		if *budget < 0 {
			return nil, fmt.Errorf("mapped data exceeds 1 MiB")
		}
		result := make([]any, len(x))
		for i, v := range x {
			mapped, err := ec.mapValue(v, item, depth+1, budget)
			if err != nil {
				return nil, fmt.Errorf("item %d: %w", i, err)
			}
			result[i] = mapped
		}
		return result, nil
	default:
		return charge(value)
	}
}
