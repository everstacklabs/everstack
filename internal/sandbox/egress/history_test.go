package egress

import (
	"fmt"
	"testing"
	"time"
)

func TestLookupHistoryBoundsAndReplaysRecentDecisions(t *testing.T) {
	history := NewLookupHistory()
	proxy := NewDNSProxy(DNSProxyConfig{Audit: history})
	now := time.Now().Truncate(time.Minute).Unix()
	history.record(AuditEvent{Domain: "old.test", Action: "allowed"}, now-180)
	for i := 0; i < 260; i++ {
		history.record(AuditEvent{Domain: fmt.Sprintf("host-%d.test", i), Action: "allowed"}, now)
	}
	history.record(AuditEvent{Domain: "denied.test", Action: "blocked"}, now)
	for i := 0; i < 2; i++ {
		source, rows := proxy.LookupSnapshot()
		if source == "" || len(rows) != 258 {
			t.Fatalf("source=%q groups=%d", source, len(rows))
		}
		var allowed, blocked int64
		for _, row := range rows {
			if row.Domain == "old.test" {
				t.Fatal("expired lookup was replayed")
			}
			if row.Action == "blocked" {
				blocked += row.Count
			} else {
				allowed += row.Count
			}
		}
		if allowed != 260 || blocked != 1 {
			t.Fatalf("allowed=%d blocked=%d", allowed, blocked)
		}
	}
}
