package traces

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type sessionListConn struct{ recordingConn }

func (c *sessionListConn) QueryRow(_ context.Context, sql string, args ...any) driver.Row {
	c.queries = append(c.queries, sql)
	c.args = append(c.args, args)
	return sessionCountRow{}
}

type sessionCountRow struct{ driver.Row }

func (sessionCountRow) Scan(dest ...any) error {
	*dest[0].(*uint64) = 0
	return nil
}

func TestSessionPaginationOrdersTiesBySessionID(t *testing.T) {
	for orderBy, want := range map[string]string{
		"": "last_trace_at", "trace_count": "trace_count",
		"total_cost": "total_cost", "first_trace_at": "first_trace_at",
	} {
		t.Run(want, func(t *testing.T) {
			conn := &sessionListConn{}
			q := NewListSessionsQuery(time.Time{}, time.Time{}, "", "", orderBy, 2, 4)
			if _, err := NewListSessionsHandler(conn).Handle(tenantCtx("tenant-a"), q); err != nil {
				t.Fatal(err)
			}
			if len(conn.queries) != 2 || !strings.Contains(conn.queries[1], "ORDER BY "+want+" DESC, session_id ASC") {
				t.Fatalf("queries = %v", conn.queries)
			}
		})
	}
}
