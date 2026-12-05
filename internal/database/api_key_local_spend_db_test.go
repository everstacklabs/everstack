package database_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestLocalKeyBudgetUpdatesAreAtomicAndSurviveReplay(t *testing.T) {
	db := hashRotationDB(t)
	up, err := os.ReadFile("migrations/sql/postgres/api_key_local_spend_20261130170000/up.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(up))
	require.NoError(t, err)
	ctx := context.Background()
	bus := database.NewInMemoryEventBus()
	require.NoError(t, database.NewProjectionManager(db, bus).Initialize(ctx))
	publish := func(kind string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		return bus.Publish(ctx, database.Event{ID: uuid.NewString(), Type: kind, Stream: "api-keys", Payload: data})
	}
	id := uuid.NewString()
	created := time.Now().Add(-time.Minute).UTC().Truncate(time.Microsecond)
	original := map[string]any{"id": id, "name": "original", "hash": "digest", "hash_version": 0, "type": "api", "sensitive_id": "masked", "org_id": "org-a", "instance_id": "instance-a", "created_at": created, "updated_at": created}
	require.NoError(t, publish("api.key.created", original))
	changed := created.Add(time.Second)
	update := map[string]any{"key_id": id, "org_id": "org-a", "name": "budgeted", "timestamp": changed, "local_spend_limits": map[string]int64{"daily_micros": 1000000, "monthly_micros": 2000000}}
	require.NoError(t, publish("api.key.updated", update))
	meter := billingmeter.NewLocalKeyMeter(db)
	_, err = meter.AcquireSpend(ctx, billingmeter.SpendAttempt{AttemptID: uuid.NewString(), OrgID: "instance-a", APIKeyID: id, EstimateMicros: 1500000})
	require.NoError(t, err)
	assert := func(name string) {
		t.Helper()
		var got string
		require.NoError(t, db.Get(&got, `SELECT name FROM api_keys WHERE id=$1`, id))
		require.Equal(t, name, got)
		usage, err := meter.ReadSpend(ctx, "instance-a", []string{id})
		require.NoError(t, err)
		require.Equal(t, int64(1000000), usage[id].DailyMicros)
		require.Equal(t, int64(2000000), usage[id].MonthlyMicros)
		require.Equal(t, int64(1500000), usage[id].Month.PendingMicros)
	}
	assert("budgeted")
	// Invalid budgets roll back the associated name/permission update too.
	update["timestamp"] = changed.Add(time.Second)
	update["name"] = "must roll back"
	update["local_spend_limits"] = map[string]int64{"daily_micros": -1}
	require.Error(t, publish("api.key.updated", update))
	assert("budgeted")
	delete(update, "local_spend_limits")
	update["name"] = "renamed"
	require.NoError(t, publish("api.key.updated", update))
	assert("renamed")
	// Rebuilding the key projection cannot erase its budget or consumption.
	_, err = db.Exec(`DELETE FROM api_keys WHERE id=$1`, id)
	require.NoError(t, err)
	require.NoError(t, publish("api.key.created", original))
	assert("renamed")
	update["timestamp"] = changed
	update["local_spend_limits"] = map[string]int64{"daily_micros": 0}
	require.NoError(t, publish("api.key.updated", update))
	assert("renamed")
	update["timestamp"] = changed.Add(2 * time.Second)
	update["org_id"] = "foreign-org"
	require.Error(t, publish("api.key.updated", update))
	assert("renamed")
}
