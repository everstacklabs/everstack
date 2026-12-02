package apikey

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// GetApiKeyByIDQuery retrieves an API key by its ID. Scoping to the caller's
// org id is required: without it any tenant could read another tenant's key
// metadata by guessing the id (small UUID space, predictable when keys are
// created in batches). The handler enforces the predicate even if a caller
// forgets, so this is defense-in-depth not just an API tweak.
type GetApiKeyByIDQuery struct {
	query.BaseQuery
	ID    string `json:"id"`
	OrgID string `json:"org_id"`
}

func NewGetApiKeyByIDQuery(id, orgID, traceID string) *GetApiKeyByIDQuery {
	return &GetApiKeyByIDQuery{
		BaseQuery: query.BaseQuery{},
		ID:        id,
		OrgID:     orgID,
	}
}

func (q GetApiKeyByIDQuery) QueryType() string { return "GetApiKeyByID" }

func (q GetApiKeyByIDQuery) Validate() error {
	if q.ID == "" {
		return fmt.Errorf("id cannot be empty")
	}
	if q.OrgID == "" {
		return fmt.Errorf("org id is required")
	}
	return nil
}

// APIKeyReadModel maps to api_keys
type APIKeyReadModel struct {
	RequestsToday int64          `db:"requests_today"`
	RequestsMonth int64          `db:"requests_month"`
	LastUsedAt    *time.Time     `db:"last_used_at" json:"last_used_at,omitempty"`
	ExpiresAt     *time.Time     `db:"expires_at" json:"expires_at,omitempty"`
	HashVersion   int64          `db:"hash_version" json:"-"`
	UserID        *string        `db:"user_id" json:"-"`
	RateLimitRPM  *int           `db:"rate_limit_rpm" json:"rate_limit_rpm"`
	Surfaces      pq.StringArray `db:"surfaces" json:"surfaces"`
	ID            string         `db:"id" json:"id"`
	Name          string         `db:"name" json:"name"`
	Hash          string         `db:"hash" json:"hash"`
	Type          string         `db:"type" json:"type"`
	SensitiveID   string         `db:"sensitive_id" json:"sensitive_id"`
	OrgID         *string        `db:"org_id" json:"org_id,omitempty"`
	InstanceID    *string        `db:"instance_id" json:"instance_id,omitempty"`
	CreatedAt     string         `db:"created_at" json:"created_at"`
	UpdatedAt     string         `db:"updated_at" json:"updated_at"`
}

// ApiKeyQueryHandler handles GetApiKeyByID queries.
type ApiKeyQueryHandler struct {
	db *sqlx.DB
}

func NewApiKeyQueryHandler(db *sqlx.DB) *ApiKeyQueryHandler { return &ApiKeyQueryHandler{db: db} }

func (h *ApiKeyQueryHandler) QueryType() string { return "GetApiKeyByID" }

func (h *ApiKeyQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*GetApiKeyByIDQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetApiKeyByIDQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"id", qry.ID,
		"correlation_id", correlationID,
	).Debug("executing get api key by id query")

	var out APIKeyReadModel
	err := h.db.GetContext(ctx, &out, `SELECT id, name, hash, type, sensitive_id, org_id, instance_id, surfaces, rate_limit_rpm, user_id, last_used_at, expires_at, created_at, updated_at, (SELECT COALESCE(SUM(calls),0) FROM api_key_activity_daily a WHERE a.api_key_id=api_keys.id::text AND a.tenant_id=COALESCE(NULLIF(api_keys.instance_id,''),api_keys.org_id) AND a.day=(now() AT TIME ZONE 'UTC')::date) AS requests_today,
(SELECT COALESCE(SUM(calls),0) FROM api_key_activity_daily a WHERE a.api_key_id=api_keys.id::text AND a.tenant_id=COALESCE(NULLIF(api_keys.instance_id,''),api_keys.org_id) AND a.day>=date_trunc('month',now() AT TIME ZONE 'UTC')::date AND a.day<=(now() AT TIME ZONE 'UTC')::date) AS requests_month FROM api_keys WHERE id = $1 AND org_id = $2`, qry.ID, qry.OrgID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute get api key by id query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	return out, nil
}

// GetApiKeyByHashQuery retrieves an API key by its hash (not revoked).
type GetApiKeyByHashQuery struct {
	query.BaseQuery
	Hash    string            `json:"hash"`
	Surface apikeylib.Surface `json:"-"`
	// CallerEnforces permits lookup only when the resolver checks every request.
	CallerEnforces bool                      `json:"-"`
	Candidates     []apikeylib.HashCandidate `json:"-"`
}

// SetCandidates enables the version-aware path only during/after rotation.
// The query carries digests, never the presented credential or hash secrets.
func (q *GetApiKeyByHashQuery) SetCandidates(candidates []apikeylib.HashCandidate) {
	if len(candidates) > 1 || (len(candidates) == 1 && candidates[0].Version > 0) {
		q.Candidates = candidates
	}
}

func NewGetApiKeyByHashQuery(hash, userID, traceID string) *GetApiKeyByHashQuery {
	return &GetApiKeyByHashQuery{BaseQuery: query.BaseQuery{}, Hash: hash}
}

func (q GetApiKeyByHashQuery) QueryType() string { return "GetApiKeyByHash" }

func (q GetApiKeyByHashQuery) Validate() error {
	if q.Hash == "" {
		return fmt.Errorf("hash cannot be empty")
	}
	return nil
}

// ApiKeyByHashQueryHandler handles GetApiKeyByHash queries (ensures not revoked).
type ApiKeyByHashQueryHandler struct{ db *sqlx.DB }

func NewApiKeyByHashQueryHandler(db *sqlx.DB) *ApiKeyByHashQueryHandler {
	return &ApiKeyByHashQueryHandler{db: db}
}

func (h *ApiKeyByHashQueryHandler) QueryType() string { return "GetApiKeyByHash" }

func (h *ApiKeyByHashQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*GetApiKeyByHashQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected GetApiKeyByHashQuery")
	}
	if len(qry.Candidates) > 0 {
		return h.lookupVersioned(ctx, qry)
	}
	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"correlation_id", correlationID,
	).Debug("executing get api key by hash query")

	var out APIKeyReadModel
	err := h.db.GetContext(ctx, &out, `SELECT id, name, hash, type, sensitive_id, org_id, instance_id, surfaces, rate_limit_rpm, user_id, last_used_at, expires_at, created_at, updated_at FROM api_keys WHERE hash IN ($1, $2) AND COALESCE(revoked, FALSE) = FALSE AND `+apikeylib.NotExpiredSQL, qry.Hash, apikeylib.StoredHashPrefix+qry.Hash)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute get api key by hash query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}
	// A surface-limited key is stored under a prefixed hash and an ordinary key
	// under the bare one (see apikeylib.StoredHashPrefix). A row where the two
	// disagree was not written by this code: refuse it rather than guess.
	prefixed := strings.HasPrefix(out.Hash, apikeylib.StoredHashPrefix)
	if prefixed != (out.Surfaces != nil) {
		return nil, nil
	}
	out.Hash = strings.TrimPrefix(out.Hash, apikeylib.StoredHashPrefix)
	if !qry.CallerEnforces && !apikeylib.Allowed(out.Surfaces, qry.Surface) {
		return nil, nil
	}
	return out, nil
}

// ListApiKeysQuery retrieves all API keys (not revoked).
type ListApiKeysQuery struct {
	query.BaseQuery
	UserID                string `json:"user_id"`
	OrgID                 string `json:"org_id"`
	InstanceID            string `json:"instance_id"`
	Type                  string `json:"type"`
	ExcludeSurfaceLimited bool   `json:"-"`
}

func NewListApiKeysQuery(userID, orgID, instanceID, type_, traceID string) *ListApiKeysQuery {
	return &ListApiKeysQuery{
		BaseQuery:  query.BaseQuery{},
		UserID:     userID,
		OrgID:      orgID,
		InstanceID: instanceID,
		Type:       type_,
	}
}

func (q ListApiKeysQuery) QueryType() string { return "ListApiKeys" }

func (q ListApiKeysQuery) Validate() error {
	return nil // All fields are optional
}

// ListApiKeysQueryHandler handles ListApiKeys queries.
type ListApiKeysQueryHandler struct {
	db *sqlx.DB
}

func NewListApiKeysQueryHandler(db *sqlx.DB) *ListApiKeysQueryHandler {
	return &ListApiKeysQueryHandler{db: db}
}

func (h *ListApiKeysQueryHandler) QueryType() string { return "ListApiKeys" }

func (h *ListApiKeysQueryHandler) Handle(ctx context.Context, q query.Query) (interface{}, error) {
	qry, ok := q.(*ListApiKeysQuery)
	if !ok {
		return nil, fmt.Errorf("invalid query type, expected ListApiKeysQuery")
	}

	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"user_id", qry.UserID,
		"org_id", qry.OrgID,
		"instance_id", qry.InstanceID,
		"type", qry.Type,
		"correlation_id", correlationID,
	).Debug("executing list api keys query")

	// Build the query with optional filters
	query := `SELECT id, name, hash, type, sensitive_id, org_id, instance_id, surfaces, rate_limit_rpm, user_id, last_used_at, expires_at, created_at, updated_at, (SELECT COALESCE(SUM(calls),0) FROM api_key_activity_daily a WHERE a.api_key_id=api_keys.id::text AND a.tenant_id=COALESCE(NULLIF(api_keys.instance_id,''),api_keys.org_id) AND a.day=(now() AT TIME ZONE 'UTC')::date) AS requests_today,
(SELECT COALESCE(SUM(calls),0) FROM api_key_activity_daily a WHERE a.api_key_id=api_keys.id::text AND a.tenant_id=COALESCE(NULLIF(api_keys.instance_id,''),api_keys.org_id) AND a.day>=date_trunc('month',now() AT TIME ZONE 'UTC')::date AND a.day<=(now() AT TIME ZONE 'UTC')::date) AS requests_month FROM api_keys WHERE COALESCE(revoked, FALSE) = FALSE`
	if qry.ExcludeSurfaceLimited {
		query += " AND (surfaces IS NULL OR surfaces && ARRAY['api:read_only','api:restricted']::text[])"
	}
	args := []interface{}{}
	argIndex := 1

	if qry.InstanceID != "" {
		query += fmt.Sprintf(" AND instance_id = $%d", argIndex)
		args = append(args, qry.InstanceID)
		argIndex++
	}

	if qry.UserID != "" {
		query += fmt.Sprintf(" AND user_id = $%d", argIndex)
		args = append(args, qry.UserID)
		argIndex++
	}

	if qry.OrgID != "" {
		query += fmt.Sprintf(" AND org_id = $%d", argIndex)
		args = append(args, qry.OrgID)
		argIndex++
	}

	if qry.Type != "" {
		query += fmt.Sprintf(" AND type = $%d", argIndex)
		args = append(args, qry.Type)
		argIndex++
	}

	query += " ORDER BY created_at DESC"

	var out []APIKeyReadModel
	err := h.db.SelectContext(ctx, &out, query, args...)
	if err != nil {
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute list api keys query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}

	return out, nil
}
