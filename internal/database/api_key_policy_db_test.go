package database_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

func TestAPIKeyPolicySurvivesReplayAndRebuild(t *testing.T) {
	db := hashRotationDB(t)
	ctx := context.Background()
	bus := database.NewInMemoryEventBus()
	pm := database.NewProjectionManager(db, bus)
	if err := pm.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	publish := func(kind string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		return bus.Publish(ctx, database.Event{ID: uuid.NewString(), Type: kind, Stream: "api-keys", Payload: data})
	}
	id := uuid.NewString()
	created := time.Now().Add(-time.Minute)
	original := map[string]any{"id": id, "name": "original", "hash": "digest", "hash_version": 0, "type": "api", "sensitive_id": "masked", "org_id": "tenant-a", "instance_id": "", "surfaces": nil, "created_at": created.Format(time.RFC3339Nano), "updated_at": created.Format(time.RFC3339Nano)}
	if err := publish("api.key.created", original); err != nil {
		t.Fatal(err)
	}
	caps, _ := apikey.PermissionCapabilities("restricted", []string{"models.read"})
	changed := time.Now()
	update := map[string]any{"key_id": id, "org_id": "tenant-a", "name": "limited", "set_permissions": true, "surfaces": caps, "timestamp": changed.Format(time.RFC3339Nano)}
	revision := apikey.CacheRevision()
	if err := publish("api.key.updated", update); err != nil {
		t.Fatal(err)
	}
	if revision == apikey.CacheRevision() {
		t.Fatal("policy change did not invalidate caches")
	}
	expectedHash := "digest"
	candidates := []apikey.HashCandidate{{Hash: "digest", Version: 0}}
	assert := func() {
		t.Helper()
		var row struct {
			Name     string
			Hash     string
			Surfaces pq.StringArray
		}
		if err := db.Get(&row, `SELECT name,hash,surfaces FROM api_keys WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		if row.Name != "limited" || row.Hash != "bot:"+expectedHash || !apikey.Permits(row.Surfaces, "models.read") || apikey.Permits(row.Surfaces, "inference.write") {
			t.Fatalf("policy lost: %+v", row)
		}
		q := apikeyq.NewGetApiKeyByHashQuery("digest", "", "")
		q.CallerEnforces = true
		q.SetCandidates(candidates)
		got, err := apikeyq.NewApiKeyByHashQueryHandler(db).Handle(ctx, q)
		if err != nil || got == nil {
			t.Fatalf("new reader rejected policy: %v", err)
		}
		var oldReaders int
		if err := db.Get(&oldReaders, `SELECT count(*) FROM api_keys WHERE hash='digest'`); err != nil || oldReaders != 0 {
			t.Fatal("old reader can elevate scoped key", err)
		}
	}
	assert()
	// Hash rotation must retain the restricted policy and update its replay ledger.
	expectedHash = "newdigest"
	candidates = []apikey.HashCandidate{{Hash: "newdigest", Version: 1}, {Hash: "digest", Version: 0}}
	q := apikeyq.NewGetApiKeyByHashQuery("newdigest", "", "")
	q.CallerEnforces = true
	q.SetCandidates(candidates)
	if result, err := apikeyq.NewApiKeyByHashQueryHandler(db).Handle(ctx, q); err != nil || result == nil {
		t.Fatal("policy hash rotation failed", err)
	}
	assert()
	if err := publish("api.key.created", original); err != nil {
		t.Fatal(err)
	}
	assert()
	if _, err := db.Exec(`DELETE FROM api_keys WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if err := publish("api.key.created", original); err != nil {
		t.Fatal(err)
	}
	assert()
	// Neither a stale event nor a different tenant may loosen the policy.
	update["surfaces"] = nil
	update["timestamp"] = created.Add(time.Second).Format(time.RFC3339Nano)
	if err := publish("api.key.updated", update); err != nil {
		t.Fatal(err)
	}
	assert()
	update["org_id"] = "tenant-b"
	update["timestamp"] = changed.Add(time.Second).Format(time.RFC3339Nano)
	if err := publish("api.key.updated", update); err == nil {
		t.Fatal("foreign tenant update accepted")
	}
	assert()
}

func TestAPIKeyMonitoringUsesTenantAndUTCWindows(t *testing.T) {
	db := hashRotationDB(t)
	migration, err := os.ReadFile("migrations/sql/postgres/bot_activity_20261110004054/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	_, err = db.Exec(`INSERT INTO api_keys(id,hash,org_id,instance_id,surfaces,created_at,updated_at,last_used_at) VALUES($1,'bot:digest','org-a','instance-a',ARRAY['api:read_only'],now(),now(),now());`, id)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`INSERT INTO api_key_activity_daily(tenant_id,api_key_id,day,surface,calls) VALUES
 ('instance-a',$1,(now() AT TIME ZONE 'UTC')::date,'inference',7),
 ('instance-a',$1,date_trunc('month',now() AT TIME ZONE 'UTC')::date,'mcp',3),
 ('foreign-tenant',$1,(now() AT TIME ZONE 'UTC')::date,'telemetry',999),
 ('instance-a',$1,(date_trunc('month',now() AT TIME ZONE 'UTC') - interval '1 day')::date,'inference',200),
 ('instance-a',$1,(now() AT TIME ZONE 'UTC')::date+1,'inference',300)`, id)
	if err != nil {
		t.Fatal(err)
	}
	q := apikeyq.NewListApiKeysQuery("", "org-a", "", "", "")
	q.ExcludeSurfaceLimited = true
	result, err := apikeyq.NewListApiKeysQueryHandler(db).Handle(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	rows := result.([]apikeyq.APIKeyReadModel)
	// First day of the month places the monthly-only MCP sample in today too.
	var firstDay bool
	if err = db.Get(&firstDay, `SELECT extract(day from now() AT TIME ZONE 'UTC')=1`); err != nil {
		t.Fatal(err)
	}
	today := int64(7)
	if firstDay {
		today = 10
	}
	if len(rows) != 1 || rows[0].RequestsToday != today || rows[0].RequestsMonth != 10 || rows[0].LastUsedAt == nil {
		t.Fatalf("incorrect activity: %+v", rows)
	}
	got, err := apikeyq.NewApiKeyQueryHandler(db).Handle(context.Background(), apikeyq.NewGetApiKeyByIDQuery(id, "org-a", ""))
	if err != nil {
		t.Fatal(err)
	}
	if got.(apikeyq.APIKeyReadModel).RequestsMonth != 10 {
		t.Fatal("get/list disagree")
	}
	got, err = apikeyq.NewApiKeyQueryHandler(db).Handle(context.Background(), apikeyq.NewGetApiKeyByIDQuery(id, "org-b", ""))
	if err != nil || got != nil {
		t.Fatalf("foreign key visible: %v", err)
	}
}
