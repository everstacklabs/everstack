package dbinspect

import (
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgproto3"
)

const (
	maxTables  = 100
	maxColumns = 32
	omitted    = "[large value omitted]"

	// Both browsing and direct lookups exclude system objects, views and
	// foreign tables. Use the catalog search path throughout.
	tableCatalog = `
 FROM pg_catalog.pg_class c
 JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace`
	visibleTable = `
 WHERE c.relkind IN ('r', 'p') AND c.relpersistence <> 't'
   AND n.nspname !~ '^pg_' AND n.nspname <> 'information_schema'
   AND pg_catalog.has_schema_privilege(n.oid, 'USAGE')
   AND pg_catalog.has_table_privilege(c.oid, 'SELECT')`
)

// PostgreSQL identifiers are limited to 63 bytes on the managed image.
// Reject NUL and overlong names before PostgreSQL can truncate or alias them.
func validIdentifier(s string) bool {
	return len(s) > 0 && len(s) <= 63 && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func validSchema(s string) bool {
	return validIdentifier(s) && !strings.HasPrefix(s, "pg_") && s != "information_schema"
}

func quoteIdentifier(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func inspectPostgres(r io.Reader, w io.Writer, req Request) (Result, error) {
	f := pgproto3.NewFrontend(r, w)
	// Even corrupt message lengths must be rejected before allocating.
	// 32 projected columns of 513 UTF-8 characters fit in this limit.
	f.SetMaxBodyLen(128 << 10)
	for _, sql := range []string{
		"BEGIN READ ONLY",
		"SET LOCAL search_path = pg_catalog",
		"SET LOCAL statement_timeout = 2500",
		"SET LOCAL lock_timeout = 1000",
	} {
		if _, err := pgQuery(f, sql, 0); err != nil {
			return Result{}, ErrUnavailable
		}
	}
	out, err := pgAction(f, req)
	if err != nil {
		return Result{}, err
	}
	if _, err := pgQuery(f, "ROLLBACK", 0); err != nil {
		return Result{}, ErrUnavailable
	}
	return out, nil
}

func pgAction(f *pgproto3.Frontend, req Request) (Result, error) {
	switch req.Action {
	case "probe":
		out, err := pgQuery(f, "SELECT 1", 1)
		if err != nil || out.Truncated || len(out.Rows) != 1 || len(out.Columns) != 1 || out.Rows[0][0] == nil || *out.Rows[0][0] != "1" {
			return Result{}, ErrUnavailable
		}
		return result(), nil
	case "tables":
		sql := `SELECT n.nspname AS "Schema", c.relname AS "Table"` + tableCatalog + visibleTable +
			" ORDER BY n.nspname, c.relname LIMIT " + strconv.Itoa(maxTables+1)
		out, err := pgQuery(f, sql, maxTables)
		if err != nil || len(out.Columns) != 2 {
			return Result{}, ErrUnavailable
		}
		for _, row := range out.Rows {
			if row[0] == nil || row[1] == nil || !validSchema(*row[0]) || !validIdentifier(*row[1]) {
				return Result{}, ErrUnavailable
			}
		}
		out.Columns = []string{"Schema", "Table"}
		return out, nil
	case "rows":
		return pgRows(f, req.Schema, req.Table)
	default:
		return Result{}, ErrInvalid
	}
}

func pgRows(f *pgproto3.Frontend, schema, table string) (Result, error) {
	if schema == "" {
		schema = "public"
	}
	name := quoteIdentifier(schema) + "." + quoteIdentifier(table)
	// Keep the target stable between the catalog check and the read. Closing
	// this one-use connection also releases the lock on any error path.
	if _, err := pgQuery(f, "LOCK TABLE ONLY "+name+" IN ACCESS SHARE MODE", 0); err != nil {
		return Result{}, err
	}
	sql := "SELECT a.attname" + tableCatalog + `
 LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped` +
		visibleTable + " AND n.nspname = $1 AND c.relname = $2 ORDER BY a.attnum LIMIT " + strconv.Itoa(maxColumns+1)
	cols, err := pgQuery(f, sql, maxColumns, schema, table)
	if err != nil || len(cols.Columns) != 1 {
		return Result{}, ErrUnavailable
	}
	if len(cols.Rows) == 0 {
		return Result{}, ErrNotFound
	}
	// Bound the projection on the server too. Avoid converting arbitrarily
	// large stored values (e.g. bytea or JSON) to their text representation.
	fields := make([]string, 0, len(cols.Rows))
	for _, row := range cols.Rows {
		if row[0] == nil && len(cols.Rows) == 1 { // A zero-column table.
			break
		}
		if row[0] == nil || !validIdentifier(*row[0]) {
			return Result{}, ErrUnavailable
		}
		col := quoteIdentifier(*row[0])
		fields = append(fields, fmt.Sprintf(
			"CASE WHEN pg_catalog.pg_column_size(t.%[1]s) > 16384 THEN '%[2]s' ELSE pg_catalog.left(t.%[1]s::pg_catalog.text, %[3]d) END AS %[1]s",
			col, omitted, maxCellBytes+1))
	}
	sql = "SELECT " + strings.Join(fields, ", ") + " FROM " + name + " AS t LIMIT " + strconv.Itoa(maxRows+1)
	out, err := pgQuery(f, sql, maxRows)
	if err != nil || len(out.Columns) != len(fields) {
		return Result{}, ErrUnavailable
	}
	out.Truncated = out.Truncated || cols.Truncated
	return out, nil
}

// Use the extended protocol for one statement at a time, bound text parameters
// and text results. Never expose notices, command tags, SQL, or diagnostics.
func pgQuery(f *pgproto3.Frontend, sql string, limit int, args ...string) (Result, error) {
	params := make([][]byte, len(args))
	for i, arg := range args {
		params[i] = []byte(arg)
	}
	f.SendParse(&pgproto3.Parse{Query: sql})
	f.SendBind(&pgproto3.Bind{Parameters: params})
	f.SendDescribe(&pgproto3.Describe{ObjectType: 'P'})
	f.SendExecute(&pgproto3.Execute{})
	f.SendSync(&pgproto3.Sync{})
	if f.Flush() != nil {
		return Result{}, ErrUnavailable
	}
	out := result()
	var described, complete, extraRow bool
	for {
		msg, err := f.Receive()
		if err != nil {
			return Result{}, ErrUnavailable
		}
		switch m := msg.(type) {
		case *pgproto3.ParseComplete, *pgproto3.BindComplete, *pgproto3.NoticeResponse, *pgproto3.ParameterStatus:
		case *pgproto3.NoData:
			if described || limit != 0 {
				return Result{}, ErrUnavailable
			}
			described = true
		case *pgproto3.RowDescription:
			if described || limit == 0 || len(m.Fields) > maxColumns {
				return Result{}, ErrUnavailable
			}
			described = true
			for _, field := range m.Fields {
				if !validIdentifier(string(field.Name)) || field.Format != 0 {
					return Result{}, ErrUnavailable
				}
				out.Columns = append(out.Columns, string(field.Name))
			}
		case *pgproto3.DataRow:
			if !described || complete || limit == 0 || len(m.Values) != len(out.Columns) {
				return Result{}, ErrUnavailable
			}
			if len(out.Rows) == limit {
				// Each bounded SELECT includes at most one lookahead row.
				if extraRow {
					return Result{}, ErrUnavailable
				}
				extraRow = true
				out.Truncated = true
				continue
			}
			row := make([]*string, len(m.Values))
			for i, v := range m.Values {
				if v != nil {
					s, cut := preview(v)
					out.Truncated = out.Truncated || cut || s == omitted
					row[i] = cell(s)
				}
			}
			out.Rows = append(out.Rows, row)
		case *pgproto3.CommandComplete:
			if !described || complete {
				return Result{}, ErrUnavailable
			}
			complete = true
		case *pgproto3.ReadyForQuery:
			// All statements must remain in our read-only transaction.
			want := byte('T')
			if sql == "ROLLBACK" {
				want = 'I'
			}
			if !complete || m.TxStatus != want {
				return Result{}, ErrUnavailable
			}
			return out, nil
		case *pgproto3.ErrorResponse:
			switch m.Code {
			case "42P01", "3F000", "42809", "42501":
				return Result{}, ErrNotFound
			}
			return Result{}, ErrUnavailable
		default:
			return Result{}, ErrUnavailable
		}
	}
}
