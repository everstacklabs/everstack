package sandbox

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox/egress"
	"github.com/jmoiron/sqlx"
	_ "github.com/lib/pq"
)

// Runs only with EVS_TRAFFIC_PG_URL pointing at a database that has the
// sandbox_traffic table.
func TestTrafficRecorderAddsCountsAcrossFlushes(t *testing.T) {
	dsn := os.Getenv("EVS_TRAFFIC_PG_URL")
	if dsn == "" {
		t.Skip("EVS_TRAFFIC_PG_URL not set")
	}
	db := sqlx.MustConnect("postgres", dsn)
	defer db.Close()
	_, _ = db.Exec(`DELETE FROM sandbox_traffic WHERE sandbox_id = 'sbx_t'`)

	r := NewTrafficRecorder(db)
	r.RecordIngress("ten", "sbx_t", 3000, 200)
	r.RecordIngress("ten", "sbx_t", 3000, 204)
	r.RecordIngress("ten", "sbx_t", 3000, 502)
	r.flush()
	r.RecordIngress("ten", "sbx_t", 3000, 0)
	r.Stop()

	rows, err := ListSandboxTraffic(context.Background(), db, "ten", "sbx_t")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, row := range rows {
		got[row.Direction+":"+row.Target+":"+row.Outcome] = row.Count
	}
	if got["in:3000:2xx"] != 3 || got["in:3000:5xx"] != 1 || len(got) != 2 {
		t.Fatalf("rows = %v", got)
	}
	if other, _ := ListSandboxTraffic(context.Background(), db, "other", "sbx_t"); len(other) != 0 {
		t.Fatalf("another tenant read %d rows", len(other))
	}
}

func TestNetworkHistoryPostgres(t *testing.T) {
	dsn := os.Getenv("EVS_TRAFFIC_PG_URL")
	if dsn == "" {
		t.Skip("EVS_TRAFFIC_PG_URL not set")
	}
	db := sqlx.MustConnect("postgres", dsn)
	defer db.Close()
	ctx := context.Background()
	id := fmt.Sprintf("history-%d", time.Now().UnixNano())
	defer func() {
		for _, table := range []string{"sandbox_network_samples", "sandbox_network_activity", "sandbox_traffic"} {
			_, _ = db.Exec("DELETE FROM "+table+" WHERE sandbox_id=$1", id)
		}
	}()
	start := time.Now().UTC().Truncate(time.Minute).Add(-10 * time.Minute)
	inst := &Instance{ID: id, Config: InstanceConfig{TenantID: "tenant"}, CreatedAt: start}
	sample := func(offset int, rx, tx int64) {
		t.Helper()
		err := saveNetwork(ctx, db, inst, &ContainerStats{NetworkCountersAvailable: true, Timestamp: start.Add(time.Duration(offset) * time.Second), NetworkRxBytes: rx, NetworkTxBytes: tx}, false)
		if err != nil {
			t.Fatal(err)
		}
	}
	sample(1, 100, 200)
	sample(31, 140, 205)
	sample(61, 0, 0)    // reset
	sample(161, 10, 20) // missing sample
	sample(191, 10, 20) // observed zero
	inst.BillingStartedAt = start.Add(200 * time.Second)
	sample(221, 1000, 1000) // new run
	read := func(tenant string) []NetworkBucket {
		t.Helper()
		rows, err := NetworkHistory(ctx, db, tenant, id, start, start.Add(5*time.Minute), 60)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	rows := read("tenant")
	if len(rows) != 5 || rows[0].RX == nil || *rows[0].RX != 40 || *rows[0].TX != 5 || rows[1].RX != nil || rows[2].RX != nil || rows[3].TX == nil || *rows[3].TX != 0 || rows[3].Seconds != 30 || rows[4].RX != nil {
		t.Fatalf("unexpected series: %+v", rows)
	}
	for _, r := range read("other") {
		if r.RX != nil {
			t.Fatal("cross-tenant counters")
		}
	}
	r := NewTrafficRecorder(db)
	key := trafficKey{"tenant", id, TrafficInbound, "8080", "5xx"}
	r.add(key, start.Add(time.Second))
	r.add(key, start.Add(61*time.Second))
	r.Stop()
	stats := &ContainerStats{DNSSource: "proxy-1", DNSCounts: []egress.LookupCount{{Domain: "example.org", Action: "blocked", Count: 3, FirstUnix: start.Unix() + 2, LastUnix: start.Unix() + 4}}}
	for _, n := range []int64{3, 4, 3} {
		stats.DNSCounts[0].Count = n
		if err := saveNetwork(ctx, db, inst, stats, true); err != nil {
			t.Fatal(err)
		}
	}
	stats.DNSSource = "restricted-source"
	if err := saveNetwork(ctx, db, inst, stats, false); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{2, 1} {
		at := start.Add(time.Duration(i) * time.Minute)
		activity, err := NetworkActivity(ctx, db, "tenant", id, at, at.Add(time.Minute))
		if err != nil || len(activity) != want {
			t.Fatalf("activity=%v err=%v", activity, err)
		}
		for _, row := range activity {
			if (row.Direction == "in" && row.Count != 1) || (row.Direction == "out" && row.Count != 4) {
				t.Errorf("wrong count: %+v", row)
			}
		}
	}
	if other, err := NetworkActivity(ctx, db, "other", id, start, start.Add(time.Hour)); err != nil || len(other) != 0 {
		t.Fatalf("cross-tenant activity: %v %v", other, err)
	}
}
