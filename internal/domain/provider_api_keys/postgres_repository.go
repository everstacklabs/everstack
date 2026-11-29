package provider_api_keys

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// PostgresRepository implements the Repository interface using PostgreSQL
type PostgresRepository struct {
	db *sqlx.DB
}

// NewPostgresRepository creates a new PostgreSQL repository
func NewPostgresRepository(db *sqlx.DB) Repository {
	return &PostgresRepository{db: db}
}

// dbProviderAPIKey is the database model
type dbProviderAPIKey struct {
	OrganizationID   *string   `db:"organization_id"`
	ID               string    `db:"id"`
	ProviderConfigID string    `db:"provider_config_id"`
	KeyName          string    `db:"key_name"`
	KeyEncrypted     string    `db:"key_encrypted"`
	Weight           int       `db:"weight"`
	IsActive         bool      `db:"is_active"`
	Source           string    `db:"source"`
	RateLimitData    []byte    `db:"rate_limit_tracking"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

// ListByProviderConfig returns all API keys for a provider configuration
func (r *PostgresRepository) ListByProviderConfig(ctx context.Context, providerConfigID string) ([]*ProviderAPIKey, error) {
	query := `
		SELECT k.id, k.provider_config_id, k.key_name, k.key_encrypted, k.weight, k.is_active,
		       COALESCE(k.source, 'manual') as source, k.rate_limit_tracking, k.created_at, k.updated_at, c.organization_id
		FROM provider_api_keys k JOIN provider_configurations c ON c.id = k.provider_config_id
		WHERE k.provider_config_id = $1
		ORDER BY k.weight DESC, k.created_at ASC
	`

	var dbKeys []dbProviderAPIKey
	if err := r.db.SelectContext(ctx, &dbKeys, query, providerConfigID); err != nil {
		if err == sql.ErrNoRows {
			return []*ProviderAPIKey{}, nil
		}
		return nil, fmt.Errorf("failed to list provider API keys: %w", err)
	}

	keys := make([]*ProviderAPIKey, len(dbKeys))
	for i, dbKey := range dbKeys {
		key, err := r.fromDB(&dbKey)
		if err != nil {
			return nil, fmt.Errorf("failed to convert key %s: %w", dbKey.ID, err)
		}
		keys[i] = key
	}

	return keys, nil
}

// Create creates a new API key
func (r *PostgresRepository) Create(ctx context.Context, key *ProviderAPIKey) error {
	dbKey, err := r.toDB(ctx, key, nil)
	if err != nil {
		return fmt.Errorf("failed to convert key for insert: %w", err)
	}

	// Default source to 'manual' if not set
	if dbKey.Source == "" {
		dbKey.Source = "manual"
	}

	query := `
		INSERT INTO provider_api_keys 
		(id, provider_config_id, key_name, key_encrypted, weight, is_active, source, rate_limit_tracking, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`

	_, err = r.db.ExecContext(ctx, query,
		dbKey.ID,
		dbKey.ProviderConfigID,
		dbKey.KeyName,
		dbKey.KeyEncrypted,
		dbKey.Weight,
		dbKey.IsActive,
		dbKey.Source,
		dbKey.RateLimitData,
		dbKey.CreatedAt,
		dbKey.UpdatedAt,
	)

	if err != nil {
		return fmt.Errorf("failed to create provider API key: %w", err)
	}

	return nil
}

// Update updates an existing API key
func (r *PostgresRepository) Update(ctx context.Context, key *ProviderAPIKey) error {
	key.UpdatedAt = time.Now()
	dbKey, err := r.toDB(ctx, key, nil)
	if err != nil {
		return fmt.Errorf("failed to convert key for update: %w", err)
	}

	query := `
		UPDATE provider_api_keys
		SET key_name = $2, key_encrypted = $3, weight = $4, is_active = $5, 
		    rate_limit_tracking = $6, updated_at = $7
		WHERE id = $1 AND provider_config_id = $8
	`

	result, err := r.db.ExecContext(ctx, query,
		dbKey.ID,
		dbKey.KeyName,
		dbKey.KeyEncrypted,
		dbKey.Weight,
		dbKey.IsActive,
		dbKey.RateLimitData,
		dbKey.UpdatedAt,
		dbKey.ProviderConfigID,
	)

	if err != nil {
		return fmt.Errorf("failed to update provider API key: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rows == 0 {
		return fmt.Errorf("provider API key not found: %s", key.ID)
	}

	return nil
}

// Delete deletes an API key by ID
func (r *PostgresRepository) Delete(ctx context.Context, id string) error {
	query := `DELETE FROM provider_api_keys WHERE id = $1`

	result, err := r.db.ExecContext(ctx, query, id)
	if err != nil {
		return fmt.Errorf("failed to delete provider API key: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rows == 0 {
		return fmt.Errorf("provider API key not found: %s", id)
	}

	return nil
}

// UpdateRateLimitData updates the rate limit tracking data for a key
func (r *PostgresRepository) UpdateRateLimitData(ctx context.Context, keyID string, data map[string]interface{}) error {
	jsonData, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("failed to marshal rate limit data: %w", err)
	}

	query := `
		UPDATE provider_api_keys
		SET rate_limit_tracking = $2, updated_at = $3
		WHERE id = $1
	`

	result, err := r.db.ExecContext(ctx, query, keyID, jsonData, time.Now())
	if err != nil {
		return fmt.Errorf("failed to update rate limit data: %w", err)
	}

	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rows == 0 {
		return fmt.Errorf("provider API key not found: %s", keyID)
	}

	return nil
}

// GetByID retrieves a single API key by ID
func (r *PostgresRepository) GetByID(ctx context.Context, id string) (*ProviderAPIKey, error) {
	query := `
		SELECT k.id, k.provider_config_id, k.key_name, k.key_encrypted, k.weight, k.is_active,
		       COALESCE(k.source, 'manual') as source, k.rate_limit_tracking, k.created_at, k.updated_at, c.organization_id
		FROM provider_api_keys k JOIN provider_configurations c ON c.id = k.provider_config_id
		WHERE k.id = $1
	`

	var dbKey dbProviderAPIKey
	if err := r.db.GetContext(ctx, &dbKey, query, id); err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("provider API key not found: %s", id)
		}
		return nil, fmt.Errorf("failed to get provider API key: %w", err)
	}

	return r.fromDB(&dbKey)
}

// toDB converts domain model to database model
func (r *PostgresRepository) toDB(ctx context.Context, key *ProviderAPIKey, orgID *string) (*dbProviderAPIKey, error) {
	var rateLimitData []byte
	var err error

	if key.RateLimitData != nil {
		rateLimitData, err = json.Marshal(key.RateLimitData)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal rate limit data: %w", err)
		}
	} else {
		rateLimitData = []byte("{}")
	}

	source := key.Source
	if source == "" {
		source = "manual"
	}

	encoded, err := r.encodeKey(ctx, key, orgID)
	if err != nil {
		return nil, err
	}
	return &dbProviderAPIKey{
		ID:               key.ID,
		ProviderConfigID: key.ProviderConfigID,
		KeyName:          key.KeyName,
		KeyEncrypted:     encoded,
		Weight:           key.Weight,
		IsActive:         key.IsActive,
		Source:           source,
		RateLimitData:    rateLimitData,
		CreatedAt:        key.CreatedAt,
		UpdatedAt:        key.UpdatedAt,
	}, nil
}

// fromDB converts database model to domain model
func (r *PostgresRepository) fromDB(dbKey *dbProviderAPIKey) (*ProviderAPIKey, error) {
	var rateLimitData map[string]interface{}
	if len(dbKey.RateLimitData) > 0 {
		if err := json.Unmarshal(dbKey.RateLimitData, &rateLimitData); err != nil {
			return nil, fmt.Errorf("failed to unmarshal rate limit data: %w", err)
		}
	}

	cipher, err := encryption.LoadProviderCredentialCipher(apikey.GetSecret())
	if err != nil {
		return nil, err
	}
	owner, err := encryption.ProviderOwner(dbKey.OrganizationID)
	if err != nil {
		return nil, err
	}
	plaintext, err := cipher.DecryptFor(owner, encryption.ProviderPoolReference(dbKey.ProviderConfigID, dbKey.KeyName), dbKey.KeyEncrypted)
	if err != nil {
		return nil, err
	}
	return &ProviderAPIKey{
		ID:               dbKey.ID,
		ProviderConfigID: dbKey.ProviderConfigID,
		KeyName:          dbKey.KeyName,
		KeyEncrypted:     plaintext,
		Weight:           dbKey.Weight,
		IsActive:         dbKey.IsActive,
		Source:           dbKey.Source,
		RateLimitData:    rateLimitData,
		CreatedAt:        dbKey.CreatedAt,
		UpdatedAt:        dbKey.UpdatedAt,
	}, nil
}

// reconcileConfigKeys compares plaintext because envelope nonces deliberately
// make equal credentials unequal at rest. Lock both manual and config rows before
// comparing, so a concurrent replacement cannot leave a stale duplicate decision.
func (r *PostgresRepository) reconcileConfigKeys(ctx context.Context, incoming *ProviderAPIKey) (bool, error) {
	tx, err := r.db.BeginTxx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("failed to begin provider key reconciliation: %w", err)
	}
	defer tx.Rollback()
	const query = `SELECT k.id, k.provider_config_id, k.key_name, k.key_encrypted, k.weight, k.is_active,
 COALESCE(k.source, 'manual') AS source, k.rate_limit_tracking, k.created_at, k.updated_at, c.organization_id
 FROM provider_api_keys k JOIN provider_configurations c ON c.id=k.provider_config_id
 WHERE k.provider_config_id=$1 ORDER BY k.id FOR UPDATE OF k`
	var rows []dbProviderAPIKey
	if err := tx.SelectContext(ctx, &rows, query, incoming.ProviderConfigID); err != nil {
		return false, fmt.Errorf("failed to inspect provider key duplicates: %w", err)
	}
	manual := make(map[string]dbProviderAPIKey)
	type configValue struct {
		row       dbProviderAPIKey
		plaintext string
	}
	var configs []configValue
	for _, row := range rows {
		decoded, err := r.fromDB(&row)
		if err != nil {
			return false, err
		}
		switch row.Source {
		case "manual":
			manual[decoded.KeyEncrypted] = row
		case "config":
			configs = append(configs, configValue{row, decoded.KeyEncrypted})
		}
	}
	for _, config := range configs {
		existing, ok := manual[config.plaintext]
		if !ok {
			continue
		}
		const remove = `DELETE FROM provider_api_keys AS config_key USING provider_api_keys AS manual_key
   WHERE config_key.id=$1 AND config_key.provider_config_id=$2 AND config_key.source='config' AND config_key.key_encrypted=$3
   AND manual_key.id=$4 AND manual_key.provider_config_id=config_key.provider_config_id AND manual_key.source='manual' AND manual_key.key_encrypted=$5`
		if _, err := tx.ExecContext(ctx, remove, config.row.ID, incoming.ProviderConfigID, config.row.KeyEncrypted, existing.ID, existing.KeyEncrypted); err != nil {
			return false, fmt.Errorf("failed to remove duplicate config key: %w", err)
		}
	}
	_, duplicate := manual[incoming.KeyEncrypted]
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("failed to commit provider key reconciliation: %w", err)
	}
	return duplicate, nil
}

// UpsertConfigKey upserts a config-sourced API key (special handling): one
// row per provider config, replaced in place on the next write.
func (r *PostgresRepository) UpsertConfigKey(ctx context.Context, key *ProviderAPIKey) error {
	duplicate, err := r.reconcileConfigKeys(ctx, key)
	if err != nil {
		return err
	}
	if duplicate {
		// The user already manages this credential. Seeding a second,
		// platform-owned row for it would be the "Config API Key" that shows
		// up alongside every key someone adds through the UI.
		return ErrConfigKeyDuplicatesManual
	}

	// Upsert: update if exists with same provider_config_id and source='config', otherwise insert
	query := `
		INSERT INTO provider_api_keys 
		(id, provider_config_id, key_name, key_encrypted, weight, is_active, source, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 'config', $7, $8)
		ON CONFLICT (provider_config_id, key_name) 
		DO UPDATE SET
			key_encrypted = EXCLUDED.key_encrypted,
			weight = EXCLUDED.weight,
			is_active = EXCLUDED.is_active,
			source = 'config',
			updated_at = EXCLUDED.updated_at
		WHERE provider_api_keys.source = 'config'
		   OR provider_api_keys.key_name = 'Config API Key'
		RETURNING id, created_at, updated_at
	`

	now := time.Now()
	if key.ID == "" {
		// Generate a proper UUID
		newID, err := uuid.NewRandom()
		if err != nil {
			return fmt.Errorf("failed to generate UUID: %w", err)
		}
		key.ID = newID.String()
	}

	var returned struct {
		ID        string    `db:"id"`
		CreatedAt time.Time `db:"created_at"`
		UpdatedAt time.Time `db:"updated_at"`
	}

	encoded, err := r.encodeKey(ctx, key, nil)
	if err != nil {
		return err
	}
	if err := r.db.GetContext(ctx, &returned, query,
		key.ID, key.ProviderConfigID, key.KeyName, encoded,
		key.Weight, key.IsActive, now, now,
	); err != nil {
		return fmt.Errorf("failed to upsert config API key: %w", err)
	}

	key.ID = returned.ID
	key.CreatedAt = returned.CreatedAt
	key.UpdatedAt = returned.UpdatedAt
	key.Source = "config"

	return nil
}

// DeactivateConfigKeys marks all config-sourced keys as inactive for a provider
func (r *PostgresRepository) DeactivateConfigKeys(ctx context.Context, providerConfigID string) error {
	query := `
		UPDATE provider_api_keys
		SET is_active = false, updated_at = $1
		WHERE provider_config_id = $2 AND source = 'config'
	`

	_, err := r.db.ExecContext(ctx, query, time.Now(), providerConfigID)
	if err != nil {
		return fmt.Errorf("failed to deactivate config keys: %w", err)
	}

	return nil
}

// Tenant-scoped variants. Each query carries the ownership predicate
// (provider_configurations.organization_id = the org parameter) in SQL, so a
// key reached by a bare id can never be read or written for another tenant
// or for a platform-owned (organization_id NULL) configuration: NULL never
// equals a parameter. Each $N is used exactly once.

func requireOrg(orgID string) error {
	if orgID == "" {
		return fmt.Errorf("org id is required")
	}
	return nil
}

// ListByProviderConfigForOrg returns the keys of a configuration orgID owns.
func (r *PostgresRepository) ListByProviderConfigForOrg(ctx context.Context, orgID, providerConfigID string) ([]*ProviderAPIKey, error) {
	if err := requireOrg(orgID); err != nil {
		return nil, err
	}
	const query = `
		SELECT k.id, k.provider_config_id, k.key_name, k.key_encrypted, k.weight, k.is_active,
		       COALESCE(k.source, 'manual') as source, k.rate_limit_tracking, k.created_at, k.updated_at, c.organization_id
		FROM provider_api_keys k
		JOIN provider_configurations c ON c.id = k.provider_config_id
		WHERE k.provider_config_id = $1 AND c.organization_id = $2
		ORDER BY k.weight DESC, k.created_at ASC
	`
	var dbKeys []dbProviderAPIKey
	if err := r.db.SelectContext(ctx, &dbKeys, query, providerConfigID, orgID); err != nil {
		return nil, fmt.Errorf("failed to list provider API keys: %w", err)
	}
	keys := make([]*ProviderAPIKey, len(dbKeys))
	for i := range dbKeys {
		key, err := r.fromDB(&dbKeys[i])
		if err != nil {
			return nil, fmt.Errorf("failed to convert key %s: %w", dbKeys[i].ID, err)
		}
		keys[i] = key
	}
	return keys, nil
}

// GetByIDForOrg retrieves a key whose configuration orgID owns.
func (r *PostgresRepository) GetByIDForOrg(ctx context.Context, orgID, id string) (*ProviderAPIKey, error) {
	if err := requireOrg(orgID); err != nil {
		return nil, err
	}
	const query = `
		SELECT k.id, k.provider_config_id, k.key_name, k.key_encrypted, k.weight, k.is_active,
		       COALESCE(k.source, 'manual') as source, k.rate_limit_tracking, k.created_at, k.updated_at, c.organization_id
		FROM provider_api_keys k
		JOIN provider_configurations c ON c.id = k.provider_config_id
		WHERE k.id = $1 AND c.organization_id = $2
	`
	var dbKey dbProviderAPIKey
	if err := r.db.GetContext(ctx, &dbKey, query, id, orgID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrKeyNotFound
		}
		return nil, fmt.Errorf("failed to get provider API key: %w", err)
	}
	return r.fromDB(&dbKey)
}

// CreateForOrg inserts key only when orgID owns key.ProviderConfigID. The
// insert selects the configuration row under the ownership predicate, so
// nothing is written (ErrKeyNotFound) for a configuration orgID does not
// own, and a duplicate-name violation can only arise on the caller's own
// configuration.
func (r *PostgresRepository) CreateForOrg(ctx context.Context, orgID string, key *ProviderAPIKey) error {
	if err := requireOrg(orgID); err != nil {
		return err
	}
	dbKey, err := r.toDB(ctx, key, &orgID)
	if err != nil {
		return fmt.Errorf("failed to convert key for insert: %w", err)
	}
	const query = `
		INSERT INTO provider_api_keys
		(id, provider_config_id, key_name, key_encrypted, weight, is_active, source, rate_limit_tracking, created_at, updated_at)
		SELECT $1::uuid, c.id, $3::text, $4::text, $5::int, $6::boolean, $7::text, $8::jsonb, $9::timestamptz, $10::timestamptz
		FROM provider_configurations c
		WHERE c.id = $2::uuid AND c.organization_id = $11
	`
	res, err := r.db.ExecContext(ctx, query,
		dbKey.ID,
		dbKey.ProviderConfigID,
		dbKey.KeyName,
		dbKey.KeyEncrypted,
		dbKey.Weight,
		dbKey.IsActive,
		dbKey.Source,
		dbKey.RateLimitData,
		dbKey.CreatedAt,
		dbKey.UpdatedAt,
		orgID,
	)
	if err != nil {
		return fmt.Errorf("failed to create provider API key: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return ErrKeyNotFound
	}
	return nil
}

// UpdateForOrg updates a key whose configuration orgID owns.
func (r *PostgresRepository) UpdateForOrg(ctx context.Context, orgID string, key *ProviderAPIKey) error {
	if err := requireOrg(orgID); err != nil {
		return err
	}
	key.UpdatedAt = time.Now()
	dbKey, err := r.toDB(ctx, key, &orgID)
	if err != nil {
		return fmt.Errorf("failed to convert key for update: %w", err)
	}
	const query = `
		UPDATE provider_api_keys AS k
		SET key_name = $2, key_encrypted = $3, weight = $4, is_active = $5,
		    rate_limit_tracking = $6, updated_at = $7
		FROM provider_configurations AS c
		WHERE k.id = $1 AND c.id = k.provider_config_id AND c.organization_id = $8 AND k.provider_config_id = $9
	`
	res, err := r.db.ExecContext(ctx, query,
		dbKey.ID,
		dbKey.KeyName,
		dbKey.KeyEncrypted,
		dbKey.Weight,
		dbKey.IsActive,
		dbKey.RateLimitData,
		dbKey.UpdatedAt,
		orgID,
		dbKey.ProviderConfigID,
	)
	if err != nil {
		return fmt.Errorf("failed to update provider API key: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return ErrKeyNotFound
	}
	return nil
}

// DeleteForOrg deletes a key whose configuration orgID owns.
func (r *PostgresRepository) DeleteForOrg(ctx context.Context, orgID, id string) error {
	if err := requireOrg(orgID); err != nil {
		return err
	}
	const query = `
		DELETE FROM provider_api_keys AS k
		USING provider_configurations AS c
		WHERE k.id = $1 AND c.id = k.provider_config_id AND c.organization_id = $2
	`
	res, err := r.db.ExecContext(ctx, query, id, orgID)
	if err != nil {
		return fmt.Errorf("failed to delete provider API key: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return ErrKeyNotFound
	}
	return nil
}

// Tenant writes pass the verified request organization, and SQL checks that it
// owns the exact parent. Unscoped writes load the owner from the parent row.
func (r *PostgresRepository) encodeKey(ctx context.Context, key *ProviderAPIKey, orgID *string) (string, error) {
	cipher, err := encryption.LoadProviderCredentialCipher(apikey.GetSecret())
	if err != nil {
		return "", err
	}
	if cipher.WritesEnvelopes() && orgID == nil {
		if err := r.db.GetContext(ctx, &orgID, `SELECT organization_id FROM provider_configurations WHERE id=$1`, key.ProviderConfigID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", ErrKeyNotFound
			}
			return "", fmt.Errorf("failed to resolve provider key ownership: %w", err)
		}
	}
	owner, err := encryption.ProviderOwner(orgID)
	if err != nil {
		return "", err
	}
	return cipher.EncryptFor(owner, encryption.ProviderPoolReference(key.ProviderConfigID, key.KeyName), key.KeyEncrypted)
}
