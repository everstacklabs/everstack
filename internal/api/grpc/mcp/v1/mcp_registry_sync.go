package v1

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/mcp"
)

// ensureServerRegistered lazily restores an MCP server from DB into the
// in-memory registry. This keeps persisted servers usable across process
// restarts.
func (s *Server) ensureServerRegistered(ctx context.Context, tenantID, serverID string) error {
	if serverID == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("server_id is required"))
	}

	if _, ok := s.registry.Get(serverID); ok {
		return nil
	}

	serverIDInt := mustParseInt64(serverID)
	if serverIDInt == 0 {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid server_id: %q", serverID))
	}

	var (
		name, serverURL, transportType, authType, authConfigJSON, headersJSON, stdioConfigJSON string
		ownerTenantID                                                                          string
		enabled                                                                                bool
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT name, url, transport_type, auth_type, auth_config, headers, stdio_config, enabled, tenant_id
		 FROM mcp_servers WHERE id = $1 AND tenant_id = $2 AND deleted_at IS NULL`,
		serverIDInt, tenantID,
	).Scan(&name, &serverURL, &transportType, &authType, &authConfigJSON, &headersJSON, &stdioConfigJSON, &enabled, &ownerTenantID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return connect.NewError(connect.CodeNotFound, errors.New("mcp server not found"))
		}
		return connect.NewError(connect.CodeInternal, fmt.Errorf("load mcp server for registry: %w", err))
	}

	if !enabled {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("mcp server %q is disabled", serverID))
	}

	// Another request may have restored the server while we were loading from DB.
	if _, ok := s.registry.Get(serverID); ok {
		return nil
	}

	cfg := buildServerConfig(serverID, ownerTenantID, name, serverURL, transportType, authType, authConfigJSON, headersJSON, stdioConfigJSON)
	if cfg.AuthConfig != nil && cfg.AuthConfig.Type == mcp.AuthTypeOAuth2 {
		if cfg.AuthConfig.AccessToken == "" {
			return connect.NewError(connect.CodeFailedPrecondition,
				fmt.Errorf("mcp server %q requires OAuth authorization before use", serverID))
		}
		cfg.OnTokenUpdate = s.makeTokenUpdateCallback(serverIDInt, tenantID)
	}

	if _, err := s.registry.Register(ctx, cfg); err != nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("register mcp server in live registry: %w", err))
	}

	logger.Info("mcp server restored to live registry",
		"server_id", serverID,
		"tenant_id", tenantID,
		"name", name,
	)
	return nil
}

// resolveServerIDForToolFromDB resolves the owning server from persisted tool
// records when the live registry is empty.
func (s *Server) resolveServerIDForToolFromDB(ctx context.Context, tenantID, toolName string) (string, error) {
	var serverID int64
	err := s.db.QueryRowContext(ctx,
		`SELECT t.server_id
		 FROM mcp_server_tools t
		 JOIN mcp_servers s ON s.id = t.server_id
		 WHERE s.deleted_at IS NULL AND s.enabled = true AND t.name = $1
		 ORDER BY t.last_seen_at DESC
		 LIMIT 1`,
		toolName,
	).Scan(&serverID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", connect.NewError(connect.CodeNotFound, fmt.Errorf("no server found for tool %q", toolName))
		}
		return "", connect.NewError(connect.CodeInternal, fmt.Errorf("resolve server for tool %q: %w", toolName, err))
	}
	return strconv.FormatInt(serverID, 10), nil
}
