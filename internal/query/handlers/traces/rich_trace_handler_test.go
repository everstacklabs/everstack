package traces

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestResourceUtilizationUsesScopedDistinctTraceSubquery(t *testing.T) {
	conn := &recordingConn{}
	_, err := NewResourceUtilizationHandler(conn).Handle(tenantCtx("inst-1"), &ResourceUtilizationQuery{TraceID: "trace"})
	if err != nil {
		t.Fatal(err)
	}
	assertRawReadsUseBridge(t, conn, "inst-1")
	if !strings.Contains(conn.queries[0], "SELECT DISTINCT TraceId FROM otel_traces WHERE TraceId = ? AND "+bridgeClause) {
		t.Fatal(conn.queries[0])
	}
	if !reflect.DeepEqual(conn.args[0], []interface{}{"trace", "inst-1", "inst-1", "trace"}) {
		t.Fatal(conn.args)
	}
	if _, err := NewResourceUtilizationHandler(nil).Handle(context.Background(), &ResourceUtilizationQuery{}); err != nil {
		t.Fatal(err)
	}
}
