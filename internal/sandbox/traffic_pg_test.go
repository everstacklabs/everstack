package sandbox

import (
	"context"
	"os"
	"testing"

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
