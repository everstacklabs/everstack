package v1

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/jmoiron/sqlx"
)

// Exercise the console's HTTP contract with a stopped sandbox and persisted rows.
func TestNetworkHistoryHTTPAfterStop(t *testing.T) {
	dsn := os.Getenv("EVS_TRAFFIC_PG_URL")
	if dsn == "" {
		t.Skip("EVS_TRAFFIC_PG_URL not set")
	}
	db := sqlx.MustConnect("postgres", dsn)
	defer db.Close()
	mgr := ownershipTestManager()
	mgr.SeedInstancesForTest(map[string]*sandbox.Instance{
		"network-http-test": {ID: "network-http-test", Name: "sleeping-vm", Status: sandbox.StatusStopped, Config: sandbox.InstanceConfig{TenantID: "tenant-a"}},
	})
	mgr.SetDBForTest(db)
	srv := &Server{sandboxMgr: mgr}
	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(-3 * time.Minute)
	for _, offset := range []int{1, 31} {
		_, err := db.Exec(`INSERT INTO sandbox_network_samples VALUES('tenant-a','network-http-test',$1,$2,$3,0)`, start.Add(time.Duration(offset)*time.Second), start, offset)
		if err != nil {
			t.Fatal(err)
		}
	}
	defer db.Exec("DELETE FROM sandbox_network_samples WHERE sandbox_id='network-http-test'")
	_, err := db.Exec(`INSERT INTO sandbox_network_activity VALUES ('tenant-a','network-http-test',$1,'in','8080','5xx','gateway',2,$1,$1),
         ('tenant-a','network-http-test',$2,'in','8081','2xx','gateway',1,$2,$2)`, start, start.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DELETE FROM sandbox_network_activity WHERE sandbox_id='network-http-test'")
	q := url.Values{"sandbox_id": {"sleeping-vm"}, "hours": {"1"}, "end": {now.Format(time.RFC3339)}, "bucket": {start.Format(time.RFC3339)}}
	request := func(tenant string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/v1/sandbox/traffic?"+q.Encode(), nil).WithContext(verifiedTenantCtx(tenant))
		srv.handleListSandboxTraffic(rec, r, nil)
		return rec
	}
	rec := request("tenant-a")
	var result struct {
		Series  []sandbox.NetworkBucket
		Traffic []sandbox.TrafficRow
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil {
		t.Fatalf("response: %d %s", rec.Code, rec.Body.String())
	}
	if len(result.Series) != 60 || len(result.Traffic) != 1 || result.Traffic[0].Count != 2 || result.Traffic[0].Target != "8080" {
		t.Fatalf("unexpected history: %+v", result)
	}
	if r := request("tenant-b"); r.Code != 404 {
		t.Fatalf("cross-tenant response: %d", r.Code)
	}
	q.Set("hours", "72")
	if r := request("tenant-a"); r.Code != 400 {
		t.Fatalf("unbounded query: %d", r.Code)
	}
}
