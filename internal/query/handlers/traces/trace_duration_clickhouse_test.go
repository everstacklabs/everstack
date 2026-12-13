package traces

import (
	"fmt"
	"testing"
)

func TestTraceDurationAcrossCollectorSchemas(t *testing.T) {
	conn := liveIdentityTestConn(t)
	for _, typ := range []string{"Int64", "UInt64"} {
		for _, root := range []bool{false, true} {
			parent, want := "parent", int64(120)
			if root {
				parent, want = "", 100
			}
			// One span begins 60ns after the other and ends 20ns later.
			stmt := fmt.Sprintf(`SELECT %s FROM (
     SELECT fromUnixTimestamp64Nano(toInt64(60*number)) AS Timestamp,
        if(number=0,'%s','first') AS ParentSpanId,
        to%s(if(number=0,100,60)) AS Duration FROM numbers(2))`, traceDurationSQL, parent, typ)
			var got int64
			if err := conn.QueryRow(t.Context(), stmt).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("root=%t Duration %s got %d want %d", root, typ, got, want)
			}
		}
	}
}
