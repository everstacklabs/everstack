package provider_config

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	poolkeys "github.com/everstacklabs/everstack/internal/domain/provider_api_keys"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
)

func TestProviderCredentialRepositoriesAndBackfill(t *testing.T) {
	t.Setenv("EVS_CREDENTIAL_MASTER_KEY", strings.Repeat("p", 40))
	t.Setenv("EVS_CREDENTIAL_KEY_ID", "providers-v1")
	t.Setenv("EVS_CREDENTIAL_PREVIOUS_KEYS", "{}")
	t.Setenv("EVS_CREDENTIAL_LEGACY_SECRET", "provider-integration-legacy")
	t.Setenv("EVS_CREDENTIAL_ALLOW_LEGACY_READ", "true")
	t.Setenv("EVS_CREDENTIAL_WRITE_ENVELOPES", "true")
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "false")
	t.Setenv("EVS_PROVIDER_CREDENTIAL_ALLOW_PLAINTEXT", "true")
	repo, db := newTrialRepoDB(t)
	pool := poolkeys.NewPostgresRepository(db)
	ctx := context.Background()
	waitForLock := func(pattern string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			var waiting bool
			if err := db.Get(&waiting, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE $1)`, pattern); err != nil {
				t.Fatal(err)
			}
			if waiting {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("operation never waited for the concurrent writer")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	legacy := &Configuration{ProviderName: "legacy-platform", APIKeyEncrypted: "legacy-platform-key", IsActive: true}
	if err := repo.Upsert(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := db.Get(&raw, `SELECT api_key_encrypted FROM provider_configurations WHERE id=$1`, legacy.ID); err != nil || raw != legacy.APIKeyEncrypted {
		t.Fatal("reader rollout changed writes", err)
	}
	t.Setenv("EVS_PROVIDER_CREDENTIAL_WRITE_ENVELOPES", "true")
	newConfig := func(org, provider, secret string) *Configuration {
		t.Helper()
		c := &Configuration{ProviderName: provider, APIKeyEncrypted: secret, IsActive: true}
		if err := repo.UpsertForOrg(ctx, org, c); err != nil {
			t.Fatal(err)
		}
		if c.APIKeyEncrypted != secret {
			t.Fatal("repository exposed ciphertext in runtime model")
		}
		return c
	}
	a := newConfig("11111111-1111-1111-1111-111111111111", "openai", "application-a")
	aAgain := newConfig("11111111-1111-1111-1111-111111111111", "openai", "application-a-updated")
	if aAgain.ID != a.ID {
		t.Fatal("upsert changed existing configuration identity")
	}
	got, err := repo.GetForOrg(ctx, "11111111-1111-1111-1111-111111111111", "openai")
	if err != nil || got.APIKeyEncrypted != "application-a-updated" {
		t.Fatal("upsert envelope did not use stable identity", err)
	}
	b := newConfig("22222222-2222-2222-2222-222222222222", "openai", "application-b")
	if err := db.Get(&raw, `SELECT api_key_encrypted FROM provider_configurations WHERE id=$1`, a.ID); err != nil || !strings.HasPrefix(raw, "evscred:v1:") {
		t.Fatal("configuration stored plaintext", err)
	}
	if _, err := db.Exec(`UPDATE provider_configurations SET api_key_encrypted=$1 WHERE id=$2`, raw, b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetForOrg(ctx, "22222222-2222-2222-2222-222222222222", "openai"); err == nil {
		t.Fatal("cross-tenant configuration accepted")
	}
	newConfig("22222222-2222-2222-2222-222222222222", "openai", "application-b")
	if err := repo.UpsertTrial(ctx, "trial-key"); err != nil {
		t.Fatal(err)
	}
	if trial, err := repo.ListTrialOwned(ctx); err != nil || len(trial) != 1 || trial[0].APIKeyEncrypted != "trial-key" {
		t.Fatal("trial key failed round trip", err)
	}
	create := func(org, parent, name, secret string) *poolkeys.ProviderAPIKey {
		t.Helper()
		key := &poolkeys.ProviderAPIKey{ID: uuid.NewString(), ProviderConfigID: parent, KeyName: name, KeyEncrypted: secret, Source: "manual", Weight: 1, IsActive: true, CreatedAt: time.Now(), UpdatedAt: time.Now()}
		if err := pool.CreateForOrg(ctx, org, key); err != nil {
			t.Fatal(err)
		}
		if key.KeyEncrypted != secret {
			t.Fatal("pool returned ciphertext to runtime")
		}
		return key
	}
	ka := create("11111111-1111-1111-1111-111111111111", a.ID, "first", "pool-a")
	kb := create("22222222-2222-2222-2222-222222222222", b.ID, "first", "pool-b")
	if err := db.Get(&raw, `SELECT key_encrypted FROM provider_api_keys WHERE id=$1`, ka.ID); err != nil || !strings.HasPrefix(raw, "evscred:v1:") {
		t.Fatal("pool stored plaintext", err)
	}
	if _, err := db.Exec(`UPDATE provider_api_keys SET key_encrypted=$1 WHERE id=$2`, raw, kb.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.GetByIDForOrg(ctx, "22222222-2222-2222-2222-222222222222", kb.ID); err == nil {
		t.Fatal("copied pool key accepted")
	}
	if err := pool.UpdateForOrg(ctx, "22222222-2222-2222-2222-222222222222", kb); err != nil {
		t.Fatal(err)
	}
	if k, err := pool.GetByID(ctx, ka.ID); err != nil || k.KeyEncrypted != "pool-a" {
		t.Fatal("unscoped reader failed tenant AAD", err)
	}
	ka.KeyName = "renamed"
	if err := pool.UpdateForOrg(ctx, "11111111-1111-1111-1111-111111111111", ka); err != nil {
		t.Fatal(err)
	}
	if k, err := pool.GetByIDForOrg(ctx, "11111111-1111-1111-1111-111111111111", ka.ID); err != nil || k.KeyEncrypted != "pool-a" || k.KeyName != "renamed" {
		t.Fatal("rename invalidated key", err)
	}
	wrong := *ka
	wrong.ProviderConfigID = b.ID
	if err := pool.UpdateForOrg(ctx, "11111111-1111-1111-1111-111111111111", &wrong); !errors.Is(err, poolkeys.ErrKeyNotFound) {
		t.Fatal("update accepted another parent", err)
	}

	// Equal plaintext has different envelopes. Config-key upserts must keep the
	// existing ID and remove only a redundant config row, leaving the manual key.
	configKey := &poolkeys.ProviderAPIKey{ProviderConfigID: a.ID, KeyName: "Config API Key", KeyEncrypted: "duplicate-secret", Weight: 1, IsActive: true, Source: "config"}
	if err := pool.UpsertConfigKey(ctx, configKey); err != nil {
		t.Fatal(err)
	}
	firstID := configKey.ID
	configKey.ID = ""
	if err := pool.UpsertConfigKey(ctx, configKey); err != nil || configKey.ID != firstID {
		t.Fatal("pool upsert identity changed", err)
	}
	manual := create("11111111-1111-1111-1111-111111111111", a.ID, "manual duplicate", "duplicate-secret")
	cipher, err := encryption.LoadProviderCredentialCipher("hash-test")
	if err != nil {
		t.Fatal(err)
	}
	org := "11111111-1111-1111-1111-111111111111"
	owner, err := encryption.ProviderOwner(&org)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := cipher.EncryptFor(owner, encryption.ProviderPoolReference(a.ID, "Config API Key"), "concurrent-replacement")
	if err != nil {
		t.Fatal(err)
	}
	duplicateTx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer duplicateTx.Rollback()
	if _, err := duplicateTx.Exec(`UPDATE provider_api_keys SET key_encrypted=$1 WHERE id=$2`, replacement, firstID); err != nil {
		t.Fatal(err)
	}
	duplicateCtx, duplicateCancel := context.WithTimeout(ctx, 10*time.Second)
	defer duplicateCancel()
	duplicateDone := make(chan error, 1)
	go func() { duplicateDone <- pool.UpsertConfigKey(duplicateCtx, configKey) }()
	waitForLock("%provider_api_keys%")
	if err := duplicateTx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-duplicateDone; !errors.Is(err, poolkeys.ErrConfigKeyDuplicatesManual) {
		t.Fatal("concurrent duplicate check failed", err)
	}
	if k, err := pool.GetByIDForOrg(ctx, org, firstID); err != nil || k.KeyEncrypted != "concurrent-replacement" {
		t.Fatal("duplicate cleanup deleted a concurrent replacement", err)
	}
	if err := pool.UpdateForOrg(ctx, org, configKey); err != nil {
		t.Fatal(err)
	}
	if err := pool.UpsertConfigKey(ctx, configKey); !errors.Is(err, poolkeys.ErrConfigKeyDuplicatesManual) {
		t.Fatal("encrypted duplicate was not detected", err)
	}
	if _, err := pool.GetByIDForOrg(ctx, "11111111-1111-1111-1111-111111111111", firstID); !errors.Is(err, poolkeys.ErrKeyNotFound) {
		t.Fatal("redundant config row remains", err)
	}
	if k, err := pool.GetByIDForOrg(ctx, "11111111-1111-1111-1111-111111111111", manual.ID); err != nil || k.KeyEncrypted != "duplicate-secret" {
		t.Fatal("manual duplicate was lost", err)
	}

	// A manual replacement must also be observed after waiting for the config
	// row. DELETE USING alone rechecks the target but not its joined manual row.
	t.Run("manual replacement during duplicate cleanup", func(t *testing.T) {
		parent := newConfig(org, "manual-race", "parent-secret")
		config := &poolkeys.ProviderAPIKey{ID: "00000000-0000-0000-0000-000000000001", ProviderConfigID: parent.ID, KeyName: "Config API Key", KeyEncrypted: "original-shared-key", Weight: 1, IsActive: true, Source: "config"}
		if err := pool.UpsertConfigKey(ctx, config); err != nil {
			t.Fatal(err)
		}
		manual := create(org, parent.ID, "manual", "original-shared-key")
		blocker, err := db.BeginTxx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Rollback()
		if _, err := blocker.Exec(`SELECT id FROM provider_api_keys WHERE id=$1 FOR UPDATE`, config.ID); err != nil {
			t.Fatal(err)
		}
		raceCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- pool.UpsertConfigKey(raceCtx, config) }()
		waitForLock("%provider_api_keys%")
		manual.KeyEncrypted = "manual-replacement"
		if err := pool.UpdateForOrg(ctx, org, manual); err != nil {
			t.Fatal(err)
		}
		if err := blocker.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal("cleanup used the old manual credential", err)
		}
		if got, err := pool.GetByIDForOrg(ctx, org, config.ID); err != nil || got.KeyEncrypted != "original-shared-key" {
			t.Fatal("manual replacement lost the config credential", err)
		}
		if got, err := pool.GetByIDForOrg(ctx, org, manual.ID); err != nil || got.KeyEncrypted != "manual-replacement" {
			t.Fatal("manual replacement was not retained", err)
		}
	})

	// Include a legacy pool value as well as the legacy configuration.
	if _, err := db.Exec(`UPDATE provider_api_keys SET key_encrypted='legacy-pool-key' WHERE id=$1`, ka.ID); err != nil {
		t.Fatal(err)
	}
	// Backfill waits for a concurrent writer and encrypts that writer's value.
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE provider_configurations SET api_key_encrypted='latest-platform-key' WHERE id=$1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	backfillCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type result struct {
		changed int64
		err     error
	}
	done := make(chan result, 1)
	go func() {
		n, e := encryption.BackfillProviderCredentials(backfillCtx, db, cipher, 100)
		done <- result{n, e}
	}()
	waitForLock("%provider_configurations%")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || r.changed != 2 {
		t.Fatal("backfill did not preserve latest writer", r.err, r.changed)
	}
	if current, err := repo.Get(ctx, "legacy-platform"); err != nil || current.APIKeyEncrypted != "latest-platform-key" {
		t.Fatal("backfill encrypted stale value", err)
	}
	if changed, err := encryption.BackfillProviderCredentials(ctx, db, cipher, 100); err != nil || changed != 0 {
		t.Fatal("retry changed current envelopes", err, changed)
	}
	if key, err := pool.GetByIDForOrg(ctx, "11111111-1111-1111-1111-111111111111", ka.ID); err != nil || key.KeyEncrypted != "legacy-pool-key" {
		t.Fatal("pool plaintext backfill failed", err)
	}
	if _, err := db.Exec(`UPDATE provider_api_keys SET key_encrypted='pool-before-concurrent' WHERE id=$1`, ka.ID); err != nil {
		t.Fatal(err)
	}
	poolTx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer poolTx.Rollback()
	if _, err := poolTx.Exec(`UPDATE provider_api_keys SET key_encrypted='pool-final-replacement' WHERE id=$1`, ka.ID); err != nil {
		t.Fatal(err)
	}
	poolDone := make(chan result, 1)
	go func() {
		n, e := encryption.BackfillProviderCredentials(backfillCtx, db, cipher, 100)
		poolDone <- result{n, e}
	}()
	waitForLock("%provider_api_keys%")
	if err := poolTx.Commit(); err != nil {
		t.Fatal(err)
	}
	poolResult := <-poolDone
	if poolResult.err != nil || poolResult.changed != 1 {
		t.Fatal("pool backfill did not wait for replacement", poolResult.err, poolResult.changed)
	}
	if key, err := pool.GetByIDForOrg(ctx, org, ka.ID); err != nil || key.KeyEncrypted != "pool-final-replacement" {
		t.Fatal("pool backfill encrypted stale value", err)
	}
	counts, err := encryption.InventoryProviderCredentials(ctx, db)
	if err != nil || counts.Legacy != 0 || counts.Enveloped < 6 {
		t.Fatal("inventory did not cover provider fields", counts, err)
	}

	// A malformed envelope rolls back the whole configuration batch.
	if _, err := db.Exec(`UPDATE provider_configurations SET api_key_encrypted=CASE WHEN id=$1 THEN 'pending-plaintext' ELSE 'evscred:v2:invalid' END WHERE id IN ($1,$2)`, legacy.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if changed, err := encryption.BackfillProviderCredentials(ctx, db, cipher, 100); err == nil || changed != 0 {
		t.Fatal("malformed provider batch accepted", err, changed)
	}
	if err := db.Get(&raw, `SELECT api_key_encrypted FROM provider_configurations WHERE id=$1`, legacy.ID); err != nil || raw != "pending-plaintext" {
		t.Fatal("failed provider batch partially committed", err)
	}
}
