package v1

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/api/grpc/mferrors"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/services/catalog_sync"
	catalogv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/catalog/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/catalog/v1/catalogconnect"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Ensure Server implements ConnectServer contract
var _ interface {
	RegisterConnectServer(...connect.Interceptor) (string, http.Handler)
	FileDescriptor() protoreflect.FileDescriptor
} = (*Server)(nil)

// Server implements the catalog gRPC service
type Server struct {
	catalogv1.UnimplementedCatalogServiceServer
	syncService *catalog_sync.Service
}

// NewServer creates a new catalog server
func NewServer(syncService *catalog_sync.Service) *Server {
	return &Server{
		syncService: syncService,
	}
}

// GetSyncService returns the catalog sync service
func (s *Server) GetSyncService() *catalog_sync.Service {
	return s.syncService
}

// CreateServerWithContext initializes the CatalogService with dependencies from context
func CreateServerWithContext(ctx context.Context) (*Server, error) {
	// Get server config from context
	serverCfgAny := ctx.Value(contextkeys.ServerConfig)
	if serverCfgAny == nil {
		return nil, fmt.Errorf("server config not found in context")
	}
	serverCfg, ok := serverCfgAny.(*validator.ServerConfig)
	if !ok {
		return nil, fmt.Errorf("invalid server config type in context")
	}

	// Load embedded models and providers defaults directly
	modelsData, providersData, err := validator.LoadModelsAndProvidersDefaults()
	if err != nil {
		return nil, fmt.Errorf("failed to load defaults: %w", err)
	}

	// Parse models defaults
	embeddedModels, err := validator.ParseModelsDefaults(modelsData)
	if err != nil {
		return nil, fmt.Errorf("failed to parse models defaults: %w", err)
	}

	// Parse providers defaults
	var embeddedProviders map[string]interface{}
	if len(providersData) > 0 {
		if err := validator.LoadYAMLIntoStruct(providersData, &embeddedProviders); err != nil {
			return nil, fmt.Errorf("failed to parse providers defaults: %w", err)
		}
	}

	// Create catalog sync config from server config
	syncConfig := catalog_sync.DefaultConfig()

	// Override with server catalog config
	catalogCfg := serverCfg.Catalog
	syncConfig.Source = catalogCfg.Source
	if catalogCfg.Source == "remote" && catalogCfg.RemoteURL != "" {
		syncConfig.RemoteURL = catalogCfg.RemoteURL
	}
	if catalogCfg.Source == "local" && catalogCfg.LocalPath != "" {
		syncConfig.LocalPath = catalogCfg.LocalPath
	}
	if catalogCfg.SyncInterval != "" {
		// Parse duration from string
		// For now, use default if parsing fails
	}
	syncConfig.EnableAutoSync = catalogCfg.EnableAutoSync

	// Initialize catalog sync service
	syncService := catalog_sync.NewService(syncConfig, embeddedModels, embeddedProviders)

	// Start the sync service
	if err = syncService.Start(ctx); err != nil {
		return nil, mferrors.MFToConnectError(fmt.Errorf("failed to start catalog sync service: %w", err))
	}

	return NewServer(syncService), nil
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return catalogv1.File_everstack_catalog_v1_catalog_service_proto
}

func (s *Server) AppName() string {
	return catalogconnect.CatalogServiceName
}

func (s *Server) MethodPrefix() string {
	return catalogconnect.CatalogServiceName
}

// GetCatalogStatus returns current catalog status
func (s *Server) GetCatalogStatus(ctx context.Context, req *connect.Request[catalogv1.GetCatalogStatusRequest]) (*connect.Response[catalogv1.CatalogStatus], error) {
	currentVersion, remoteVersion, hasUpdates, newModelsCount, newProvidersCount, lastSync := s.syncService.GetStatus()

	// Get sync URL/path from service config
	syncSource := s.syncService.GetSyncSource()

	// Format timestamps, handle zero time
	lastSyncStr := ""
	lastCheckStr := ""
	if !lastSync.IsZero() {
		lastSyncStr = lastSync.Format(time.RFC3339)
		lastCheckStr = lastSync.Format(time.RFC3339)
	}

	status := &catalogv1.CatalogStatus{
		CurrentVersion:    currentVersion,
		RemoteVersion:     remoteVersion,
		LastCheck:         lastCheckStr,
		SyncEnabled:       s.syncService.IsAutoSyncEnabled(),
		SyncUrl:           syncSource,
		NewModelsCount:    int32(newModelsCount),
		NewProvidersCount: int32(newProvidersCount),
		LastSync:          lastSyncStr,
		HasUpdates:        hasUpdates,
	}

	return connect.NewResponse(status), nil
}

// GetChangelog returns changelog for catalog updates
func (s *Server) GetChangelog(ctx context.Context, req *connect.Request[catalogv1.GetChangelogRequest]) (*connect.Response[catalogv1.Changelog], error) {
	_, remoteVersion, _, _, _, lastSync := s.syncService.GetStatus()

	newModels := s.syncService.GetNewModels()
	newProviders := s.syncService.GetNewProviders()
	updatedModels := s.syncService.GetUpdatedModels()
	deprecatedItems := s.syncService.GetDeprecatedItems()

	// If no changes, return empty changelog
	if len(newModels) == 0 && len(newProviders) == 0 && len(updatedModels) == 0 && len(deprecatedItems) == 0 {
		return connect.NewResponse(&catalogv1.Changelog{
			Entries: []*catalogv1.ChangelogEntry{},
		}), nil
	}

	// Create a single changelog entry for the latest sync
	entry := &catalogv1.ChangelogEntry{
		Version:          remoteVersion,
		Date:             lastSync.Format("2006-01-02"),
		Description:      formatChangeDescription(len(newProviders), len(newModels), len(updatedModels), len(deprecatedItems)),
		NewModels:        newModels,
		NewProviders:     newProviders,
		UpdatedModels:    updatedModels,
		DeprecatedModels: deprecatedItems,
	}

	return connect.NewResponse(&catalogv1.Changelog{
		Entries: []*catalogv1.ChangelogEntry{entry},
	}), nil
}

// formatChangeDescription creates a human-readable description of changes
func formatChangeDescription(providers, models, updated, deprecated int) string {
	parts := []string{}
	if providers > 0 {
		parts = append(parts, fmt.Sprintf("%d new provider(s)", providers))
	}
	if models > 0 {
		parts = append(parts, fmt.Sprintf("%d new model(s)", models))
	}
	if updated > 0 {
		parts = append(parts, fmt.Sprintf("%d updated model(s)", updated))
	}
	if deprecated > 0 {
		parts = append(parts, fmt.Sprintf("%d deprecated item(s)", deprecated))
	}

	if len(parts) == 0 {
		return "No changes"
	}

	result := strings.Join(parts, ", ")
	return "Catalog updated: " + result
}

// GetNewModels returns list of new models and providers
func (s *Server) GetNewModels(ctx context.Context, req *connect.Request[catalogv1.GetNewModelsRequest]) (*connect.Response[catalogv1.NewModels], error) {
	newModels := s.syncService.GetNewModels()
	newProviders := s.syncService.GetNewProviders()

	// Convert to proto format
	protoModels := make([]*catalogv1.NewModel, 0, len(newModels)+len(newProviders))

	// Add new models
	for _, modelName := range newModels {
		protoModels = append(protoModels, &catalogv1.NewModel{
			Name:        modelName,
			DisplayName: modelName,
			Provider:    "", // Will be filled from model name if needed
		})
	}

	// Add new providers (represented as models with provider name)
	for _, providerName := range newProviders {
		protoModels = append(protoModels, &catalogv1.NewModel{
			Name:        providerName,
			DisplayName: providerName + " (Provider)",
			Provider:    providerName,
		})
	}

	return connect.NewResponse(&catalogv1.NewModels{
		Models:     protoModels,
		TotalCount: int32(len(protoModels)),
	}), nil
}

// TriggerSync triggers manual catalog sync
func (s *Server) TriggerSync(ctx context.Context, req *connect.Request[catalogv1.TriggerSyncRequest]) (*connect.Response[catalogv1.SyncStatus], error) {
	logger.Debug("catalog_api: received sync trigger request")

	err := s.syncService.TriggerSync(ctx)
	if err != nil {
		logger.Errorf("catalog_api: sync failed: %v", err)
		return connect.NewResponse(&catalogv1.SyncStatus{
			Success: false,
			Message: mferrors.MFToConnectError(err).Error(),
		}), nil
	}

	_, remoteVersion, _, newModelsCount, newProvidersCount, _ := s.syncService.GetStatus()

	logger.Debugf("catalog_api: sync completed - version: %s, new models: %d, new providers: %d",
		remoteVersion, newModelsCount, newProvidersCount)

	return connect.NewResponse(&catalogv1.SyncStatus{
		Success:           true,
		Message:           "Sync completed successfully",
		Version:           remoteVersion,
		NewModelsCount:    int32(newModelsCount),
		NewProvidersCount: int32(newProvidersCount),
	}), nil
}
