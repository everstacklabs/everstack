package apikey

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/query"
)

// GetApiKeyByIDQuery retrieves an API key by its ID (Postgres only).
// Note: API key plaintext is never stored; only hash is returned.
type GetApiKeyByIDQuery struct {
	query.BaseQuery
	ID string `json:"id"`
}

func NewGetApiKeyByIDQuery(id, userID, traceID string) *GetApiKeyByIDQuery {
	return &GetApiKeyByIDQuery{
		BaseQuery: query.BaseQuery{},
		ID:        id,
	}
}

func (q GetApiKeyByIDQuery) QueryType() string { return "GetApiKeyByID" }

func (q GetApiKeyByIDQuery) Validate() error {
	if q.ID == "" {
		return fmt.Errorf("id cannot be empty")
	}
	return nil
}

// APIKeyReadModel maps to everstack.api_keys
type APIKeyReadModel struct {
	ID        string `db:"id" json:"id"`
	Name      string `db:"name" json:"name"`
	Hash      string `db:"hash" json:"hash"`
	Type      string `db:"type" json:"type"`
	CreatedAt string `db:"created_at" json:"created_at"`
	UpdatedAt string `db:"updated_at" json:"updated_at"`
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
	err := h.db.GetContext(ctx, &out, `SELECT id, name, hash, type, created_at, updated_at FROM everstack.api_keys WHERE id = $1`, qry.ID)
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
	Hash string `json:"hash"`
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
	correlationID := correlation.GetCorrelationID(ctx)
	logger.WithFields(
		"query_type", qry.QueryType(),
		"correlation_id", correlationID,
	).Debug("executing get api key by hash query")

	var out APIKeyReadModel
	err := h.db.GetContext(ctx, &out, `SELECT id, name, hash, type, created_at, updated_at FROM everstack.api_keys WHERE hash = $1 AND COALESCE(revoked, FALSE) = FALSE`, qry.Hash)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		logger.WithFields(
			"query_type", qry.QueryType(),
			"error", err.Error(),
			"correlation_id", correlationID,
		).Error("failed to execute get api key by hash query")
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}
	return out, nil
}
