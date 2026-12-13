// Package schemaguard lets tests check hand-written SELECT column lists
// against the read-model structs they scan into and against the columns the
// Postgres migrations actually create, without a live database.
//
// sqlx fails a scan with "missing destination name" when a query returns a
// column the struct has no db tag for. `SELECT *` turns every later
// `ALTER TABLE ... ADD COLUMN` into exactly that failure, so read models use
// explicit column lists and a test asserts each list stays in step with both
// its struct and the schema.
package schemaguard

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Schema maps table name to its set of column names.
type Schema map[string]map[string]bool

var (
	lineComment  = regexp.MustCompile(`--[^\n]*`)
	blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	createTable  = regexp.MustCompile(`(?i)CREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([\w."]+)\s*\(`)
	alterTable   = regexp.MustCompile(`(?i)ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?([\w."]+)\s+`)
	versionDir   = regexp.MustCompile(`_(\d{14})$`)
)

// LoadPostgres parses every up.sql under dir (the folder-style migration
// root, e.g. internal/database/migrations/sql/postgres) in version order and
// returns the resulting columns per table.
func LoadPostgres(dir string) (Schema, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type mig struct {
		version string
		path    string
	}
	var migs []mig
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		m := versionDir.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		p := filepath.Join(dir, e.Name(), "up.sql")
		if _, err := os.Stat(p); err != nil {
			continue
		}
		migs = append(migs, mig{version: m[1], path: p})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })

	schema := Schema{}
	for _, m := range migs {
		raw, err := os.ReadFile(m.path)
		if err != nil {
			return nil, err
		}
		apply(schema, string(raw))
	}
	return schema, nil
}

func tableName(raw string) string {
	raw = strings.ReplaceAll(raw, `"`, "")
	if i := strings.LastIndex(raw, "."); i >= 0 {
		raw = raw[i+1:]
	}
	return strings.ToLower(raw)
}

func apply(schema Schema, sql string) {
	sql = blockComment.ReplaceAllString(sql, " ")
	sql = lineComment.ReplaceAllString(sql, " ")

	for _, loc := range createTable.FindAllStringSubmatchIndex(sql, -1) {
		table := tableName(sql[loc[2]:loc[3]])
		body, ok := balanced(sql, loc[1]-1)
		if !ok {
			continue
		}
		cols := schema[table]
		if cols == nil {
			cols = map[string]bool{}
			schema[table] = cols
		}
		for _, def := range splitTopLevel(body) {
			fields := strings.Fields(def)
			if len(fields) == 0 {
				continue
			}
			switch strings.ToUpper(fields[0]) {
			case "CONSTRAINT", "PRIMARY", "UNIQUE", "FOREIGN", "CHECK", "EXCLUDE", "LIKE":
				continue
			}
			cols[strings.ToLower(strings.Trim(fields[0], `"`))] = true
		}
	}

	for _, loc := range alterTable.FindAllStringSubmatchIndex(sql, -1) {
		table := tableName(sql[loc[2]:loc[3]])
		end := statementEnd(sql, loc[1])
		cols := schema[table]
		if cols == nil {
			cols = map[string]bool{}
			schema[table] = cols
		}
		for _, action := range splitTopLevel(sql[loc[1]:end]) {
			fields := strings.Fields(action)
			upper := make([]string, len(fields))
			for i, f := range fields {
				upper[i] = strings.ToUpper(f)
			}
			if len(fields) < 2 {
				continue
			}
			switch upper[0] {
			case "ADD":
				i := 1
				if upper[i] == "CONSTRAINT" || upper[i] == "PRIMARY" || upper[i] == "UNIQUE" ||
					upper[i] == "FOREIGN" || upper[i] == "CHECK" || upper[i] == "EXCLUDE" {
					continue
				}
				if upper[i] == "COLUMN" {
					i++
				}
				if i+2 < len(fields) && upper[i] == "IF" && upper[i+1] == "NOT" && upper[i+2] == "EXISTS" {
					i += 3
				}
				if i < len(fields) {
					cols[strings.ToLower(strings.Trim(fields[i], `"`))] = true
				}
			case "DROP":
				if upper[1] != "COLUMN" {
					continue
				}
				i := 2
				if i+1 < len(fields) && upper[i] == "IF" && upper[i+1] == "EXISTS" {
					i += 2
				}
				if i < len(fields) {
					delete(cols, strings.ToLower(strings.Trim(fields[i], `"`)))
				}
			case "RENAME":
				if len(fields) >= 5 && upper[1] == "COLUMN" && upper[3] == "TO" {
					delete(cols, strings.ToLower(strings.Trim(fields[2], `"`)))
					cols[strings.ToLower(strings.Trim(fields[4], `"`))] = true
				}
			}
		}
	}
}

// balanced returns the text inside the parenthesis opening at open.
func balanced(s string, open int) (string, bool) {
	depth := 0
	inQuote := false
	for i := open; i < len(s); i++ {
		c := s[i]
		if c == '\'' {
			inQuote = !inQuote
		}
		if inQuote {
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[open+1 : i], true
			}
		}
	}
	return "", false
}

func statementEnd(s string, from int) int {
	depth := 0
	inQuote := false
	for i := from; i < len(s); i++ {
		c := s[i]
		if c == '\'' {
			inQuote = !inQuote
		}
		if inQuote {
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ';':
			if depth <= 0 {
				return i
			}
		}
	}
	return len(s)
}

// splitTopLevel splits on commas that are not nested in parentheses or quotes.
func splitTopLevel(s string) []string {
	var out []string
	depth := 0
	inQuote := false
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\'' {
			inQuote = !inQuote
		}
		if inQuote {
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	if rest := strings.TrimSpace(s[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

// SelectColumn is one entry of a SELECT list.
type SelectColumn struct {
	// Name is the output column name sqlx maps to a db tag.
	Name string
	// Qualifier is the table alias before the dot, if any.
	Qualifier string
	// Computed is true for `expr AS alias` entries; those are not checked
	// against the migrated schema.
	Computed bool
}

var asAlias = regexp.MustCompile(`(?is)\s+AS\s+"?(\w+)"?\s*$`)

// ParseSelectList parses a comma separated SELECT list such as
// "id, eri.status, (SELECT 1) AS one".
func ParseSelectList(list string) []SelectColumn {
	var out []SelectColumn
	for _, entry := range splitTopLevel(list) {
		if entry == "" {
			continue
		}
		if m := asAlias.FindStringSubmatch(entry); m != nil {
			out = append(out, SelectColumn{Name: strings.ToLower(m[1]), Computed: true})
			continue
		}
		col := SelectColumn{Name: strings.ToLower(strings.Trim(entry, `"`))}
		if i := strings.LastIndex(entry, "."); i >= 0 {
			col.Qualifier = strings.ToLower(entry[:i])
			col.Name = strings.ToLower(strings.Trim(entry[i+1:], `"`))
		}
		out = append(out, col)
	}
	return out
}

// DBTags returns the db struct tags of model (a struct value or pointer).
func DBTags(model interface{}) []string {
	t := reflect.TypeOf(model)
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	var out []string
	for i := 0; i < t.NumField(); i++ {
		tag := t.Field(i).Tag.Get("db")
		if tag == "" || tag == "-" {
			continue
		}
		out = append(out, strings.Split(tag, ",")[0])
	}
	return out
}

// Case describes one read model and the SELECT list that feeds it.
type Case struct {
	Name    string
	Columns string
	Model   interface{}
	// Tables maps a qualifier ("" for unqualified columns) to its table.
	Tables map[string]string
}

// Check asserts that the SELECT list and the struct's db tags name exactly
// the same columns, and that every plain column exists in the migrated
// schema for its table.
func Check(t testing.TB, schema Schema, c Case) {
	t.Helper()
	selected := map[string]bool{}
	for _, col := range ParseSelectList(c.Columns) {
		if selected[col.Name] {
			t.Errorf("%s: column %q selected twice", c.Name, col.Name)
		}
		selected[col.Name] = true
		if col.Computed {
			continue
		}
		table, ok := c.Tables[col.Qualifier]
		if !ok {
			t.Errorf("%s: no table mapped for qualifier %q (column %q)", c.Name, col.Qualifier, col.Name)
			continue
		}
		cols, ok := schema[table]
		if !ok {
			t.Errorf("%s: migrations never create table %q", c.Name, table)
			continue
		}
		if !cols[col.Name] {
			t.Errorf("%s: column %s.%s is not created by any migration", c.Name, table, col.Name)
		}
	}
	tags := map[string]bool{}
	for _, tag := range DBTags(c.Model) {
		tags[tag] = true
		if !selected[tag] {
			t.Errorf("%s: struct tag %q is not selected", c.Name, tag)
		}
	}
	for name := range selected {
		if !tags[name] {
			t.Errorf("%s: selected column %q has no db tag on %T (sqlx: missing destination name)", c.Name, name, c.Model)
		}
	}
}

// RepoPostgresDir walks up from the working directory to find the gateway
// Postgres migration root.
func RepoPostgresDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for dir := wd; ; dir = filepath.Dir(dir) {
		p := filepath.Join(dir, "internal", "database", "migrations", "sql", "postgres")
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			return p, nil
		}
		if filepath.Dir(dir) == dir {
			return "", fmt.Errorf("postgres migrations dir not found above %s", wd)
		}
	}
}
