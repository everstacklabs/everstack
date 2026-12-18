package traces

import (
	"testing"
	"time"
)

func TestParseTrafficFilter(t *testing.T) {
	for _, raw := range []string{`{"wrong_name":"security"}`, `{"model":["test"]}`, `{"tags":[""]}`, `{"tags":42}`, `{"metadata":["region"]}`, `{}{}`} {
		if _, err := ParseTrafficFilter([]byte(raw)); err == nil {
			t.Fatalf("unrecognized filter accepted %s", raw)
		}
	}
}

func TestTrafficSamplesClickHouse(t *testing.T) {
	conn := liveIdentityTestConn(t)
	ctx := t.Context()
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	// Root and child have disjoint attributes. The tenant on a span must
	// always outrank the resource fallback. A judge call must never re-enter.
	for _, id := range []string{"one", "two", "foreign", "judge", "incomplete", "partial-tag"} {
		spanTenant, session, reply, tags := "t", "session", "answer", `["tag-a","tag-b"]`
		switch id {
		case "two":
			spanTenant = ""
		case "foreign":
			spanTenant = "other"
		case "judge":
			session = AuxiliarySessionPrefix + "abc"
		case "incomplete":
			reply = ""
		case "partial-tag":
			tags = `["tag-aa","tag-b"]`
		}
		for _, parent := range []string{"", "root"} {
			attrs := map[string]string{"tenant.id": spanTenant}
			if parent == "" {
				attrs["trace.input"] = "question"
				attrs["trace.output"] = reply
				attrs["trace.tags"] = tags
				attrs["trace.metadata"] = `{"region":"west","index":2}`
				attrs["trace.session_id"] = session
				attrs["trace.user_id"] = "customer"
			} else {
				attrs["model.served"] = "target"
				attrs["model.requested"] = "alias"
				attrs["provider"] = "local"
				attrs["sdk.key"] = "flat"
			}
			if err := conn.Exec(ctx, `INSERT INTO otel_traces (Timestamp, TraceId, SpanId, ParentSpanId, SpanName,ServiceName,ResourceAttributes,SpanAttributes) VALUES (fromUnixTimestamp64Nano(?),?,?,?,?,?,?,?)`, start.Add(time.Second+678*time.Nanosecond).UnixNano(), id, id+parent, parent, "chat", "gateway", map[string]string{"tenant.id": "t", "deployment.environment": "prod"}, attrs); err != nil {
				t.Fatal(err)
			}
		}
	}
	f, err := ParseTrafficFilter([]byte(`{"user_id":"customer","environment":"prod","tags":["tag-a","tag-b"],"metadata":["region=west","index=2","sdk.key=flat"],"model":"target","provider":"local"}`))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := TrafficSamples(ctx, conn, "t", f, start, time.Time{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "one" || rows[1].ID != "two" || rows[0].Input != "question" || rows[0].Output != "answer" || rows[0].Environment != "prod" {
		t.Fatalf("wrong cohort %+v", rows)
	}
	f.Model = "alias"
	f.SessionID = "session"
	more, err := TrafficSamples(ctx, conn, "t", f, start, rows[0].At, rows[0].ID)
	if err != nil || len(more) != 1 || more[0].ID != "two" {
		t.Fatalf("cursor %+v %v", more, err)
	}
	if _, err := TrafficSamples(ctx, conn, "", f, start, time.Time{}, ""); err == nil {
		t.Fatal("empty tenant accepted")
	}
}
