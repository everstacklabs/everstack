package v1

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/api/grpc/mferrors"
	"github.com/everstacklabs/everstack/internal/domain/provider_api_keys"
	"github.com/everstacklabs/everstack/internal/domain/provider_config"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/services/config_sync"
	"github.com/everstacklabs/everstack/internal/services/provider_catalog"
	provider_config_svc "github.com/everstacklabs/everstack/internal/services/provider_config"
	providerspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1/providersconnect"
	"github.com/google/uuid"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Ensure Server implements ConnectServer contract
var _ interface {
	RegisterConnectServer(...connect.Interceptor) (string, http.Handler)
	FileDescriptor() protoreflect.FileDescriptor
} = (*Server)(nil)

// Server implements the ProvidersService gRPC server
type Server struct {
	catalog       *provider_catalog.Service
	configService *provider_config_svc.Service
	syncWorker    *config_sync.Worker
	db            *sqlx.DB // Added for API key repository access
}

// NewServerWithDB creates a new ProvidersService server with database access
func NewServerWithDB(
	catalog *provider_catalog.Service,
	configService *provider_config_svc.Service,
	syncWorker *config_sync.Worker,
	db *sqlx.DB,
) *Server {
	return &Server{
		catalog:       catalog,
		configService: configService,
		syncWorker:    syncWorker,
		db:            db,
	}
}

// GetCatalog returns the provider catalog service
func (s *Server) GetCatalog() *provider_catalog.Service {
	return s.catalog
}

// CreateServerWithContext initializes the ProvidersService with dependencies from context
func CreateServerWithContext(ctx context.Context, configPath string) (*Server, error) {
	// Get database from context
	dbAny := ctx.Value(contextkeys.PrimaryDB)
	if dbAny == nil {
		return nil, mferrors.MFToConnectError(fmt.Errorf("primary database not found in context"))
	}
	db, ok := dbAny.(*sqlx.DB)
	if !ok {
		return nil, mferrors.MFToConnectError(fmt.Errorf("invalid database type in context"))
	}

	// Initialize provider catalog service (loads defaults)
	catalog, err := provider_catalog.New()
	if err != nil {
		return nil, mferrors.MFToConnectError(fmt.Errorf("failed to initialize provider catalog: %w", err))
	}

	// Connect to catalog sync service if available for dynamic provider updates
	if catalogSyncAny := ctx.Value(contextkeys.CatalogSync); catalogSyncAny != nil {
		if catalogSync, ok := catalogSyncAny.(provider_catalog.CatalogSyncService); ok {
			catalog.SetCatalogSync(catalogSync)
		}
	}

	// Initialize repository
	repo := provider_config.NewRepository(db)

	// Initialize config service
	configService := provider_config_svc.New(catalog, repo)

	// Initialize reconciler and run startup reconciliation
	reconciler := config_sync.NewReconciler(repo, configPath)
	if err := reconciler.ReconcileOnStartup(ctx); err != nil {
		return nil, mferrors.MFToConnectError(fmt.Errorf("failed to reconcile YAML and database: %w", err))
	}

	// Initialize and start sync worker
	syncWorker := config_sync.NewWorker(repo, configPath)
	syncWorker.Start()

	return NewServerWithDB(catalog, configService, syncWorker, db), nil
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return providerspb.File_everstack_providers_providers_service_proto
}

func (s *Server) AppName() string {
	return providersconnect.ProvidersServiceName
}

func (s *Server) MethodPrefix() string {
	return providersconnect.ProvidersServiceName
}

// RegisterGateway wires REST endpoints under /v1 via grpc-gateway
func (s *Server) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return providerspb.RegisterProvidersServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

// API Key Management Methods

// AddProviderAPIKey adds a new API key to a provider configuration
func (s *Server) AddProviderAPIKey(ctx context.Context, req *connect.Request[providerspb.AddProviderAPIKeyRequest]) (*connect.Response[providerspb.AddProviderAPIKeyResponse], error) {
	msg := req.Msg

	// Validate request
	if msg.ProviderConfigId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provider_config_id is required"))
	}
	if msg.KeyName == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("key_name is required"))
	}
	if msg.ApiKey == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("api_key is required"))
	}
	if msg.Weight <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("weight must be greater than 0"))
	}

	// TODO: Encrypt API key before storing (matching existing TODO in provider_config service)
	// For now, store as-is for consistency
	encryptedKey := msg.ApiKey

	// Create repository
	repo := provider_api_keys.NewPostgresRepository(s.db)

	// Create new API key
	newKey := &provider_api_keys.ProviderAPIKey{
		ID:               uuid.New().String(),
		ProviderConfigID: msg.ProviderConfigId,
		KeyName:          msg.KeyName,
		KeyEncrypted:     encryptedKey,
		Weight:           int(msg.Weight),
		IsActive:         true,
		RateLimitData:    make(map[string]interface{}),
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
	}

	if err := repo.Create(ctx, newKey); err != nil {
		if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "unique constraint") {
			return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("API key with name '%s' already exists for this provider", msg.KeyName))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to create API key: %w", err))
	}

	// Return created key
	return connect.NewResponse(&providerspb.AddProviderAPIKeyResponse{
		Key: &providerspb.ProviderAPIKey{
			Id:               newKey.ID,
			ProviderConfigId: newKey.ProviderConfigID,
			KeyName:          newKey.KeyName,
			KeyMasked:        maskAPIKey(newKey.KeyEncrypted),
			Weight:           int32(newKey.Weight),
			IsActive:         newKey.IsActive,
			CreatedAt:        newKey.CreatedAt.Format(time.RFC3339),
			UpdatedAt:        newKey.UpdatedAt.Format(time.RFC3339),
		},
	}), nil
}

// UpdateAPIKeyWeight updates the weight of an API key for load balancing
func (s *Server) UpdateAPIKeyWeight(ctx context.Context, req *connect.Request[providerspb.UpdateAPIKeyWeightRequest]) (*connect.Response[providerspb.UpdateAPIKeyWeightResponse], error) {
	msg := req.Msg

	// Validate request
	if msg.KeyId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("key_id is required"))
	}
	if msg.Weight <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("weight must be greater than 0"))
	}

	// Create repository
	repo := provider_api_keys.NewPostgresRepository(s.db)

	// Get existing key
	existingKey, err := repo.GetByID(ctx, msg.KeyId)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("API key not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get API key: %w", err))
	}

	// Update weight
	existingKey.Weight = int(msg.Weight)
	existingKey.UpdatedAt = time.Now()

	if err := repo.Update(ctx, existingKey); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to update API key weight: %w", err))
	}

	// Return updated key
	return connect.NewResponse(&providerspb.UpdateAPIKeyWeightResponse{
		Key: &providerspb.ProviderAPIKey{
			Id:               existingKey.ID,
			ProviderConfigId: existingKey.ProviderConfigID,
			KeyName:          existingKey.KeyName,
			KeyMasked:        maskAPIKey(existingKey.KeyEncrypted),
			Weight:           int32(existingKey.Weight),
			IsActive:         existingKey.IsActive,
			CreatedAt:        existingKey.CreatedAt.Format(time.RFC3339),
			UpdatedAt:        existingKey.UpdatedAt.Format(time.RFC3339),
		},
	}), nil
}

// ToggleAPIKey activates or deactivates an API key
func (s *Server) ToggleAPIKey(ctx context.Context, req *connect.Request[providerspb.ToggleAPIKeyRequest]) (*connect.Response[providerspb.ToggleAPIKeyResponse], error) {
	msg := req.Msg

	// Validate request
	if msg.KeyId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("key_id is required"))
	}

	// Create repository
	repo := provider_api_keys.NewPostgresRepository(s.db)

	// Get existing key
	existingKey, err := repo.GetByID(ctx, msg.KeyId)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("API key not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get API key: %w", err))
	}

	// Toggle active status
	existingKey.IsActive = msg.IsActive
	existingKey.UpdatedAt = time.Now()

	if err := repo.Update(ctx, existingKey); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to toggle API key: %w", err))
	}

	// Return updated key
	return connect.NewResponse(&providerspb.ToggleAPIKeyResponse{
		Key: &providerspb.ProviderAPIKey{
			Id:               existingKey.ID,
			ProviderConfigId: existingKey.ProviderConfigID,
			KeyName:          existingKey.KeyName,
			KeyMasked:        maskAPIKey(existingKey.KeyEncrypted),
			Weight:           int32(existingKey.Weight),
			IsActive:         existingKey.IsActive,
			CreatedAt:        existingKey.CreatedAt.Format(time.RFC3339),
			UpdatedAt:        existingKey.UpdatedAt.Format(time.RFC3339),
		},
	}), nil
}

// DeleteProviderAPIKey deletes an API key
func (s *Server) DeleteProviderAPIKey(ctx context.Context, req *connect.Request[providerspb.DeleteProviderAPIKeyRequest]) (*connect.Response[providerspb.DeleteProviderAPIKeyResponse], error) {
	msg := req.Msg

	// Validate request
	if msg.KeyId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("key_id is required"))
	}

	// Create repository
	repo := provider_api_keys.NewPostgresRepository(s.db)

	// Verify key exists before deleting
	_, err := repo.GetByID(ctx, msg.KeyId)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("API key not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get API key: %w", err))
	}

	// Delete the key
	if err := repo.Delete(ctx, msg.KeyId); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to delete API key: %w", err))
	}

	return connect.NewResponse(&providerspb.DeleteProviderAPIKeyResponse{
		Success: true,
	}), nil
}

// ListProviderAPIKeys lists all API keys for a provider configuration
func (s *Server) ListProviderAPIKeys(ctx context.Context, req *connect.Request[providerspb.ListProviderAPIKeysRequest]) (*connect.Response[providerspb.ListProviderAPIKeysResponse], error) {
	msg := req.Msg

	// Validate request
	if msg.ProviderConfigId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provider_config_id is required"))
	}

	// Create repository
	repo := provider_api_keys.NewPostgresRepository(s.db)

	// List keys
	keys, err := repo.ListByProviderConfig(ctx, msg.ProviderConfigId)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to list API keys: %w", err))
	}

	// Convert to protobuf
	pbKeys := make([]*providerspb.ProviderAPIKey, len(keys))
	for i, key := range keys {
		pbKeys[i] = &providerspb.ProviderAPIKey{
			Id:               key.ID,
			ProviderConfigId: key.ProviderConfigID,
			KeyName:          key.KeyName,
			KeyMasked:        maskAPIKey(key.KeyEncrypted),
			Weight:           int32(key.Weight),
			IsActive:         key.IsActive,
			CreatedAt:        key.CreatedAt.Format(time.RFC3339),
			UpdatedAt:        key.UpdatedAt.Format(time.RFC3339),
		}
	}

	return connect.NewResponse(&providerspb.ListProviderAPIKeysResponse{
		Keys: pbKeys,
	}), nil
}

// maskAPIKey masks an API key for display (shows only first 4 and last 4 characters)
func maskAPIKey(key string) string {
	if len(key) <= 8 {
		return "****"
	}
	return key[:4] + strings.Repeat("*", len(key)-8) + key[len(key)-4:]
}
