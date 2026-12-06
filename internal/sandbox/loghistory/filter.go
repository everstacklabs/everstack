package loghistory

import (
	"fmt"
	"strconv"
	"strings"
)

// Limits on what a client may send.
const (
	MaxFilterGroups  = 8
	MaxFilterClauses = 16
	MaxClauseValue   = 512
	DefaultPageLimit = 500
	MaxPageLimit     = 1000
)

type fieldKind int

const (
	kindKeyword fieldKind = iota // exact match, lower-cased
	kindString                   // exact or substring
	kindNumber
	kindText
)

type fieldDef struct {
	column string
	kind   fieldKind
}

// fields is the whitelist of filterable fields. Anything else is rejected;
// columns are never taken from the client.
var fields = map[string]fieldDef{
	"stream":    {"stream", kindKeyword},
	"source":    {"source", kindKeyword},
	"level":     {"level", kindKeyword},
	"session":   {"session_id", kindString},
	"command":   {"command", kindString},
	"exit_code": {"exit_code", kindNumber},
	"text":      {"line", kindText},
}

// Validate checks a filter against the whitelist and limits.
func (f Filter) Validate() error {
	if len(f) > MaxFilterGroups {
		return fmt.Errorf("filter: at most %d OR groups", MaxFilterGroups)
	}
	terms := 0
	for _, group := range f {
		if len(group) == 0 {
			return fmt.Errorf("filter: empty group")
		}
		terms += len(group)
		if terms > MaxFilterClauses {
			return fmt.Errorf("filter: at most %d terms", MaxFilterClauses)
		}
		for _, c := range group {
			if _, _, err := c.predicate(); err != nil {
				return err
			}
		}
	}
	return nil
}

// predicate compiles one clause to a row-level SQL condition with one bound
// argument, plus whether the clause is negated. Negated clauses are applied
// at block level ("the block has no row where ...").
func (c Clause) predicate() (string, []any, error) {
	def, ok := fields[c.Field]
	if !ok {
		return "", nil, fmt.Errorf("filter: unknown field %q", c.Field)
	}
	if len(c.Value) > MaxClauseValue {
		return "", nil, fmt.Errorf("filter: value for %s is too long", c.Field)
	}
	switch def.kind {
	case kindKeyword:
		switch c.Op {
		case "=", "!=":
			return def.column + " = ?", []any{strings.ToLower(strings.TrimSpace(c.Value))}, nil
		}
	case kindString:
		switch c.Op {
		case "=", "!=":
			return def.column + " = ?", []any{c.Value}, nil
		case "contains", "not_contains":
			return "positionCaseInsensitiveUTF8(" + def.column + ", ?) > 0", []any{c.Value}, nil
		}
	case kindText:
		switch c.Op {
		case "contains", "not_contains", "=", "!=":
			return "positionCaseInsensitiveUTF8(" + def.column + ", ?) > 0", []any{c.Value}, nil
		}
	case kindNumber:
		n, err := strconv.ParseInt(strings.TrimSpace(c.Value), 10, 32)
		if err != nil {
			return "", nil, fmt.Errorf("filter: %s needs a whole number", c.Field)
		}
		switch c.Op {
		case "=", "!=":
			return def.column + " = ?", []any{int32(n)}, nil
		case ">", ">=", "<", "<=":
			return def.column + " " + c.Op + " ?", []any{int32(n)}, nil
		}
	}
	return "", nil, fmt.Errorf("filter: operator %q does not apply to %s", c.Op, c.Field)
}

func (c Clause) negated() bool {
	return c.Op == "!=" || c.Op == "not_contains"
}

// havingSQL compiles the filter into a HAVING condition over rows grouped by
// block_id: a positive clause holds when some row of the block matches, a
// negated clause when no row does.
func (f Filter) havingSQL() (string, []any, error) {
	if err := f.Validate(); err != nil {
		return "", nil, err
	}
	var groups []string
	var args []any
	for _, group := range f {
		var terms []string
		for _, c := range group {
			pred, a, err := c.predicate()
			if err != nil {
				return "", nil, err
			}
			cmp := "> 0"
			if c.negated() {
				cmp = "= 0"
			}
			terms = append(terms, "countIf("+pred+") "+cmp)
			args = append(args, a...)
		}
		groups = append(groups, "("+strings.Join(terms, " AND ")+")")
	}
	return strings.Join(groups, " OR "), args, nil
}

// matchesBlock evaluates the filter in memory against all rows of one block.
// It mirrors havingSQL and backs the in-memory store used in tests.
func (f Filter) matchesBlock(rows []Row) bool {
	if len(f) == 0 {
		return true
	}
	for _, group := range f {
		ok := true
		for _, c := range group {
			hit := false
			for _, r := range rows {
				if c.matchRow(r) {
					hit = true
					break
				}
			}
			if hit == c.negated() {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func (c Clause) matchRow(r Row) bool {
	def := fields[c.Field]
	var v string
	switch c.Field {
	case "stream":
		v = r.Stream
	case "source":
		v = r.Source
	case "level":
		v = r.Level
	case "session":
		v = r.SessionID
	case "command":
		v = r.Command
	case "text":
		v = r.Line
	case "exit_code":
		if r.ExitCode == nil {
			return false
		}
		n, err := strconv.ParseInt(strings.TrimSpace(c.Value), 10, 32)
		if err != nil {
			return false
		}
		x := int64(*r.ExitCode)
		switch c.Op {
		case ">":
			return x > n
		case ">=":
			return x >= n
		case "<":
			return x < n
		case "<=":
			return x <= n
		default:
			return x == n
		}
	}
	switch def.kind {
	case kindKeyword:
		return v == strings.ToLower(strings.TrimSpace(c.Value))
	case kindString:
		if c.Op == "contains" || c.Op == "not_contains" {
			return strings.Contains(strings.ToLower(v), strings.ToLower(c.Value))
		}
		return v == c.Value
	default:
		return strings.Contains(strings.ToLower(v), strings.ToLower(c.Value))
	}
}
