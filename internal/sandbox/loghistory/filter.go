package loghistory

import (
	"encoding/hex"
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
			if _, _, err := c.predicate("value"); err != nil {
				return err
			}
		}
	}
	return nil
}

// predicate compiles one clause to a row-level SQL condition with one bound
// argument, plus whether the clause is negated. Negated clauses are applied
// at block level ("the block has no row where ...").
func (c Clause) predicate(parameter string) (string, string, error) {
	def, ok := fields[c.Field]
	if !ok {
		return "", "", fmt.Errorf("filter: unknown field %q", c.Field)
	}
	if len(c.Value) > MaxClauseValue {
		return "", "", fmt.Errorf("filter: value for %s is too long", c.Field)
	}
	// Hex transports arbitrary string bytes through ClickHouse's parameter
	// text decoding without interpreting whitespace or backslash escapes.
	str := "unhex({" + parameter + ":String})"
	switch def.kind {
	case kindKeyword:
		switch c.Op {
		case "=", "!=":
			return def.column + " = " + str, hex.EncodeToString([]byte(strings.ToLower(strings.TrimSpace(c.Value)))), nil
		}
	case kindString:
		switch c.Op {
		case "=", "!=":
			return def.column + " = " + str, hex.EncodeToString([]byte(c.Value)), nil
		case "contains", "not_contains":
			return "positionCaseInsensitiveUTF8(" + def.column + ", " + str + ") > 0", hex.EncodeToString([]byte(c.Value)), nil
		}
	case kindText:
		switch c.Op {
		case "contains", "not_contains", "=", "!=":
			return "positionCaseInsensitiveUTF8(" + def.column + ", " + str + ") > 0", hex.EncodeToString([]byte(c.Value)), nil
		}
	case kindNumber:
		n, err := strconv.ParseInt(strings.TrimSpace(c.Value), 10, 32)
		if err != nil {
			return "", "", fmt.Errorf("filter: %s needs a whole number", c.Field)
		}
		number := "{" + parameter + ":Int32}"
		switch c.Op {
		case "=", "!=":
			return def.column + " = " + number, strconv.FormatInt(n, 10), nil
		case ">", ">=", "<", "<=":
			return def.column + " " + c.Op + " " + number, strconv.FormatInt(n, 10), nil
		}
	}
	return "", "", fmt.Errorf("filter: operator %q does not apply to %s", c.Op, c.Field)
}

func (c Clause) bindPredicate(params map[string]string) (string, error) {
	name := "term" + strconv.Itoa(len(params))
	predicate, value, err := c.predicate(name)
	if err == nil {
		params[name] = value
	}
	return predicate, err
}

func (c Clause) negated() bool {
	return c.Op == "!=" || c.Op == "not_contains"
}

// havingSQL compiles the filter into a HAVING condition over rows grouped by
// block_id: a positive clause holds when some row of the block matches, a
// negated clause when no row does.
func (f Filter) havingSQL(params map[string]string) (string, error) {
	var groups []string
	for _, group := range f {
		var terms []string
		for _, c := range group {
			pred, err := c.bindPredicate(params)
			if err != nil {
				return "", err
			}
			cmp := "> 0"
			if c.negated() {
				cmp = "= 0"
			}
			terms = append(terms, "countIf("+pred+") "+cmp)
		}
		groups = append(groups, "("+strings.Join(terms, " AND ")+")")
	}
	return strings.Join(groups, " OR "), nil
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
