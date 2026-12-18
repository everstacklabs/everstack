package executors

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/everstacklabs/everstack/internal/workflows/contract"
	"github.com/everstacklabs/everstack/internal/workflows/engine"
)

const maxItems = 1000
const maxDataBytes = 1 << 20

// SetFieldsExecutor resolves all fields against the same input before
// assigning any variables. Mapping order never depends on Go map iteration.
type SetFieldsExecutor struct{}

func (*SetFieldsExecutor) NodeType() string { return "setFields" }
func (*SetFieldsExecutor) Execute(_ context.Context, n *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	fields, ok := n.Config["fields"].(map[string]any)
	if !ok || len(fields) == 0 || len(fields) > 128 {
		return fail("setFields requires 1 to 128 fields")
	}
	for name := range fields {
		if err := contract.ValidateVariableName(name); err != nil {
			return engine.NodeResult{Error: err}
		}
	}
	value, err := ec.MapValue(fields, nil)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	result := dataResult(value.(map[string]any))
	if result.Error == nil {
		for k, v := range result.Output {
			ec.SetVariable(k, v)
		}
		ec.SetNodeData("fields", strconv.Itoa(len(result.Output)))
	}
	return result
}

func fail(format string, args ...any) engine.NodeResult {
	return engine.NodeResult{Error: fmt.Errorf(format, args...)}
}
func dataResult(output map[string]any) engine.NodeResult {
	if b, err := json.Marshal(output); err != nil || len(b) > maxDataBytes {
		return fail("step output must be valid JSON up to 1 MiB")
	}
	return engine.NodeResult{NextHandle: "out", Output: output}
}

func sourceValue(source string, ec *engine.ExecutionContext) (any, error) {
	expr := strings.TrimSpace(source)
	if strings.HasPrefix(expr, "{{") && strings.HasSuffix(expr, "}}") {
		expr = strings.TrimSpace(expr[2 : len(expr)-2])
	}
	v, ok := ec.Lookup(expr, nil)
	if !ok {
		return nil, fmt.Errorf("no value for %q", source)
	}
	if s, ok := v.(string); ok {
		if len(s) > maxDataBytes {
			return nil, fmt.Errorf("source exceeds 1 MiB")
		}
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			return nil, fmt.Errorf("expected JSON at %q", source)
		}
	}
	return v, nil
}

func sourceItems(source string, ec *engine.ExecutionContext) ([]any, error) {
	v, err := sourceValue(source, ec)
	if err != nil {
		return nil, err
	}
	items, ok := v.([]any)
	if !ok || len(items) > maxItems {
		return nil, fmt.Errorf("expected an array of up to %d items at %q", maxItems, source)
	}
	return items, nil
}

func numeric(v any) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(engine.Text(v)), 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// Compare values without executing user-supplied code. Equality keeps JSON
// types distinct. Ordered comparisons also accept numeric text from forms.
func compare(left any, found bool, op string, right any) (bool, error) {
	switch op {
	case "exists":
		return found, nil
	case "missing":
		return !found, nil
	}
	if !found {
		return false, nil
	}
	switch op {
	case "equals", "notEquals":
		a, _ := json.Marshal(left)
		b, _ := json.Marshal(right)
		return (string(a) == string(b)) == (op == "equals"), nil
	case "contains":
		return strings.Contains(engine.Text(left), engine.Text(right)), nil
	case "startsWith":
		return strings.HasPrefix(engine.Text(left), engine.Text(right)), nil
	case "endsWith":
		return strings.HasSuffix(engine.Text(left), engine.Text(right)), nil
	case "gt", "gte", "lt", "lte":
		l, lok := numeric(left)
		r, rok := numeric(right)
		if !lok || !rok {
			return false, fmt.Errorf("ordered comparison requires numbers")
		}
		switch op {
		case "gt":
			return l > r, nil
		case "gte":
			return l >= r, nil
		case "lt":
			return l < r, nil
		default:
			return l <= r, nil
		}
	}
	return false, fmt.Errorf("unsupported comparison %q", op)
}

// ItemsExecutor transforms a bounded collection without mutating the array
// stored in the previous node's ledger.
type ItemsExecutor struct{}

func (*ItemsExecutor) NodeType() string { return "items" }
func (*ItemsExecutor) Execute(ctx context.Context, n *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	items, err := sourceItems(n.GetConfigString("source"), ec)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	field, operation := n.GetConfigString("field"), n.GetConfigString("operation")
	ec.SetNodeData("input_count", strconv.Itoa(len(items)))
	ec.SetNodeData("operation", operation)
	out := make([]any, 0, len(items))
	switch operation {
	case "limit":
		limit, offset := n.GetConfigInt("limit"), n.GetConfigInt("offset")
		if limit < 1 || limit > maxItems || offset < 0 {
			return fail("limit must be between 1 and %d and offset cannot be negative", maxItems)
		}
		start := min(offset, len(items))
		out = items[start : start+min(len(items)-start, limit)]
	case "sort":
		type row struct {
			item   any
			number float64
			text   string
		}
		rows := make([]row, len(items))
		allNumbers := true
		for i, item := range items {
			key, ok := contract.LookupPath(item, field)
			if !ok {
				return fail("item %d has no field %q", i, field)
			}
			num, isNumber := numeric(key)
			allNumbers = allNumbers && isNumber
			rows[i] = row{item, num, engine.Text(key)}
		}
		descending := n.GetConfigBool("descending")
		sort.SliceStable(rows, func(i, j int) bool {
			if descending {
				i, j = j, i
			}
			if allNumbers {
				return rows[i].number < rows[j].number
			}
			return rows[i].text < rows[j].text
		})
		for _, r := range rows {
			out = append(out, r.item)
		}
	case "map", "filter", "unique", "sum", "flatten", "count":
		seen := map[string]bool{}
		var total float64
		size := 0
		for i, item := range items {
			if err := ctx.Err(); err != nil {
				return engine.NodeResult{Error: err}
			}
			scope := &engine.ItemScope{Value: item, Index: i}
			key, found := contract.LookupPath(item, field)
			switch operation {
			case "map":
				fields, ok := n.Config["fields"].(map[string]any)
				if !ok || len(fields) == 0 {
					return fail("map requires a fields object")
				}
				mapped, err := ec.MapValue(fields, scope)
				if err != nil {
					return fail("item %d: %w", i, err)
				}
				b, err := json.Marshal(mapped)
				size += len(b)
				if err != nil || size > maxDataBytes {
					return fail("mapped data exceeds 1 MiB")
				}
				out = append(out, mapped)
			case "filter":
				var right any
				var err error
				if op := n.GetConfigString("operator"); op != "exists" && op != "missing" {
					right, err = ec.MapValue(n.Config["value"], scope)
				}
				if err != nil {
					return fail("item %d: %w", i, err)
				}
				match, err := compare(key, found, n.GetConfigString("operator"), right)
				if err != nil {
					return fail("item %d: %w", i, err)
				}
				if match {
					out = append(out, item)
				}
			case "unique":
				if !found {
					return fail("item %d has no field %q", i, field)
				}
				b, _ := json.Marshal(key)
				if !seen[string(b)] {
					seen[string(b)] = true
					out = append(out, item)
				}
			case "sum":
				num, ok := numeric(key)
				if !found || !ok {
					return fail("item %d must contain a number at %q", i, field)
				}
				total += num
			case "flatten":
				nested, ok := key.([]any)
				if !ok || len(nested)+len(out) > maxItems {
					return fail("flatten requires arrays totalling at most %d items", maxItems)
				}
				out = append(out, nested...)
			}
		}
		if operation == "sum" || operation == "count" {
			if operation == "count" {
				total = float64(len(items))
			}
			return dataResult(map[string]any{"count": len(items), "value": total})
		}
	default:
		return fail("unsupported items operation %q", operation)
	}
	ec.SetNodeData("count", strconv.Itoa(len(out)))
	return dataResult(map[string]any{"items": out, "count": len(out)})
}

// MergeExecutor combines two already-produced datasets by reference. Neither
// source is executed again and neither source map is changed.
type MergeExecutor struct{}

func (*MergeExecutor) NodeType() string { return "merge" }
func (*MergeExecutor) Execute(_ context.Context, n *engine.GraphNode, ec *engine.ExecutionContext) engine.NodeResult {
	left, err := sourceValue(n.GetConfigString("left"), ec)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	right, err := sourceValue(n.GetConfigString("right"), ec)
	if err != nil {
		return engine.NodeResult{Error: err}
	}
	op := n.GetConfigString("operation")
	ec.SetNodeData("operation", op)
	if op == "object" {
		l, lok := left.(map[string]any)
		r, rok := right.(map[string]any)
		if !lok || !rok {
			return fail("object merge requires two objects")
		}
		merged := make(map[string]any, len(l)+len(r))
		for k, v := range l {
			merged[k] = v
		}
		for k, v := range r {
			merged[k] = v
		}
		return dataResult(map[string]any{"value": merged})
	}
	l, lok := left.([]any)
	r, rok := right.([]any)
	if !lok || !rok || len(l) > maxItems || len(r) > maxItems {
		return fail("merge requires two arrays of at most %d items", maxItems)
	}
	items := make([]any, 0, len(l))
	switch op {
	case "append":
		if len(l)+len(r) > maxItems {
			return fail("combined array exceeds %d items", maxItems)
		}
		items = append(append(items, l...), r...)
	case "zip":
		if len(l) != len(r) {
			return fail("zip requires arrays of equal length")
		}
		for i, v := range l {
			items = append(items, map[string]any{"left": v, "right": r[i]})
		}
	case "join":
		field := n.GetConfigString("field")
		if field == "" {
			return fail("join requires a matching field")
		}
		index := make(map[string]any, len(r))
		for _, v := range r {
			key, ok := contract.LookupPath(v, field)
			if !ok {
				return fail("right item has no field %q", field)
			}
			b, _ := json.Marshal(key)
			if _, dup := index[string(b)]; dup {
				return fail("right join keys must be unique")
			}
			index[string(b)] = v
		}
		size := 0
		for _, v := range l {
			key, ok := contract.LookupPath(v, field)
			if !ok {
				continue
			}
			b, _ := json.Marshal(key)
			if match, found := index[string(b)]; found {
				pair := map[string]any{"left": v, "right": match}
				raw, _ := json.Marshal(pair)
				size += len(raw)
				if size > maxDataBytes {
					return fail("joined data exceeds 1 MiB")
				}
				items = append(items, pair)
			}
		}
	default:
		return fail("unsupported merge operation %q", op)
	}
	ec.SetNodeData("count", strconv.Itoa(len(items)))
	return dataResult(map[string]any{"items": items, "count": len(items)})
}
