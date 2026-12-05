package database_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/database"
	apikey "github.com/everstacklabs/everstack/internal/lib/apikey"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	"github.com/google/uuid"
)

// An expired key is refused by every lookup, on both the plain and the
// version-aware path, yet stays visible to its owners with its expiry.
func TestAPIKeyExpiryRefusesExpiredKeysAndSurvivesReplay(t *testing.T) {
	db := hashRotationDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`CREATE TABLE api_key_activity_daily (api_key_id text, tenant_id text, day date, calls bigint)`); err != nil {
		t.Fatal(err)
	}
	bus := database.NewInMemoryEventBus()
	pm := database.NewProjectionManager(db, bus)
	if err := pm.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	create := func(secret string, expiresAt *time.Time) (string, string, database.Event) {
		t.Helper()
		hash, _ := apikey.HashWithSecret(secret, "expiry-test-secret")
		id := uuid.NewString()
		payload := map[string]interface{}{"id": id, "name": secret, "hash": hash, "type": "API_KEY_TYPE_ORG", "sensitive_id": "masked", "user_id": "creator", "org_id": "org", "instance_id": "", "created_at": time.Now().Format(time.RFC3339), "updated_at": time.Now().Format(time.RFC3339)}
		if expiresAt != nil {
			payload["expires_at"] = expiresAt.UTC().Format(time.RFC3339Nano)
		}
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		event := database.Event{Type: "api.key.created", Stream: "api-keys", Payload: data}
		if err := bus.Publish(ctx, event); err != nil {
			t.Fatal(err)
		}
		return id, hash, event
	}
	handler := apikeyq.NewApiKeyByHashQueryHandler(db)
	lookup := func(hash string, versioned bool) *apikeyq.APIKeyReadModel {
		t.Helper()
		q := apikeyq.NewGetApiKeyByHashQuery(hash, "", "")
		q.CallerEnforces = true
		if versioned {
			q.SetCandidates([]apikey.HashCandidate{{Hash: hash, Version: 1}, {Hash: hash, Version: 0}})
		}
		res, err := handler.Handle(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		if res == nil {
			return nil
		}
		rm := res.(apikeyq.APIKeyReadModel)
		return &rm
	}

	future := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	past := time.Now().Add(-time.Minute)
	liveID, liveHash, liveEvent := create("live-key", &future)
	expiredID, expiredHash, _ := create("expired-key", &past)
	_, foreverHash, _ := create("forever-key", nil)

	for _, versioned := range []bool{false, true} {
		got := lookup(liveHash, versioned)
		if got == nil || got.ExpiresAt == nil || !got.ExpiresAt.Equal(future) {
			t.Fatalf("versioned=%v: live key lookup = %+v, want expiry %v", versioned, got, future)
		}
		if got := lookup(expiredHash, versioned); got != nil {
			t.Fatalf("versioned=%v: expired key was accepted", versioned)
		}
		if got := lookup(foreverHash, versioned); got == nil || got.ExpiresAt != nil {
			t.Fatalf("versioned=%v: key without expiry = %+v", versioned, got)
		}
	}

	// Owners still see the expired key, with its expiry, to know why it fails.
	res, err := apikeyq.NewListApiKeysQueryHandler(db).Handle(ctx, apikeyq.NewListApiKeysQuery("", "org", "", "", ""))
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]apikeyq.APIKeyReadModel{}
	for _, rm := range res.([]apikeyq.APIKeyReadModel) {
		listed[rm.ID] = rm
	}
	if rm, ok := listed[expiredID]; !ok || rm.ExpiresAt == nil {
		t.Fatalf("expired key missing from list or without expiry: %+v", rm)
	}
	byID, err := apikeyq.NewApiKeyQueryHandler(db).Handle(ctx, apikeyq.NewGetApiKeyByIDQuery(liveID, "org", ""))
	if err != nil || byID.(apikeyq.APIKeyReadModel).ExpiresAt == nil {
		t.Fatalf("get by id lost the expiry: %v", err)
	}

	// Replaying the created event, as a projection rebuild does, keeps it.
	if _, err := db.Exec(`DELETE FROM api_keys WHERE id=$1`, liveID); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(ctx, liveEvent); err != nil {
		t.Fatal(err)
	}
	if got := lookup(liveHash, false); got == nil || got.ExpiresAt == nil || !got.ExpiresAt.Equal(future) {
		t.Fatalf("replay lost the expiry: %+v", got)
	}

	// A row whose updated_at moved past the event (hash upgrade, policy edit)
	// after losing its expiry, e.g. rebuilt by an older gateway, gets it back.
	if _, err := db.Exec(`UPDATE api_keys SET expires_at=NULL, updated_at=now() + interval '1 hour' WHERE id=$1`, liveID); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(ctx, liveEvent); err != nil {
		t.Fatal(err)
	}
	if got := lookup(liveHash, false); got == nil || got.ExpiresAt == nil || !got.ExpiresAt.Equal(future) {
		t.Fatalf("replay behind a newer updated_at lost the expiry: %+v", got)
	}

	// The raw CLI lookup carries the same predicate.
	var n int
	if err := db.Get(&n, `SELECT count(*) FROM api_keys WHERE hash = $1 AND NOT revoked AND surfaces IS NULL AND `+apikey.NotExpiredSQL, expiredHash); err != nil || n != 0 {
		t.Fatalf("CLI predicate admitted expired key: n=%d err=%v", n, err)
	}
}
