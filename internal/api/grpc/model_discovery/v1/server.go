package model_discovery

import (
	"context"
	"fmt"
	"net/http"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/domain/custom_models"
	"github.com/everstacklabs/everstack/internal/domain/provider_config"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/services/model_discovery"
	providerspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/model_discovery/v1"
	modeldiscoveryconnect "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/model_discovery/v1/model_discoveryconnect"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Server implements the ModelDiscoveryService gRPC server
type Server struct {
	providerspb.UnimplementedModelDiscoveryServiceServer
	discoveryService *model_discovery.Service
	customModelsRepo *custom_models.Repository
	providerRepo     *provider_config.Repository
}

// NewServer creates a new model discovery gRPC server
func NewServer(
	discoveryService *model_discovery.Service,
	customModelsRepo *custom_models.Repository,
	providerRepo *provider_config.Repository,
) *Server {
	return &Server{
		discoveryService: discoveryService,
		customModelsRepo: customModelsRepo,
		providerRepo:     providerRepo,
	}
}

// SearchModels searches for available models from a meta-provider
func (s *Server) SearchModels(ctx context.Context, req *connect.Request[providerspb.SearchModelsRequest]) (*connect.Response[providerspb.SearchModelsResponse], error) {
	if req.Msg.ProviderName == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provider_name is required"))
	}

	// Get provider configuration to check if it supports discovery and get API key
	var apiKey string
	if req.Msg.UseProviderApiKey {
		providerConfig, err := s.providerRepo.Get(ctx, req.Msg.ProviderName)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get provider configuration: %w", err))
		}
	}

	var discoveredModels []model_discovery.DiscoveredModel
	var err error

	switch req.Msg.ProviderName {
	case "openrouter":
		discoveredModels, err = s.discoveryService.SearchOpenRouterModels(ctx, apiKey, req.Msg.Query, int(req.Msg.Limit))
	case "huggingface":
		discoveredModels, err = s.discoveryService.SearchHuggingFaceModels(ctx, apiKey, req.Msg.Query, int(req.Msg.Limit))
	case "ollama":
		// For Ollama, we might need a custom base URL from provider config
		baseURL := "http://localhost:11434"
		if req.Msg.UseProviderApiKey {
			providerConfig, _ := s.providerRepo.Get(ctx, req.Msg.ProviderName)
			if providerConfig != nil && providerConfig.CustomBaseURL != nil {
				baseURL = *providerConfig.CustomBaseURL
			}
		}
		discoveredModels, err = s.discoveryService.ListOllamaModels(ctx, baseURL)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provider %s does not support model discovery", req.Msg.ProviderName))
	}

	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to search models: %w", err))
	}

	// Convert to protobuf models
	pbModels := make([]*providerspb.DiscoveredModel, len(discoveredModels))
	for i, model := range discoveredModels {
		pbModels[i] = &providerspb.DiscoveredModel{
			Id:            model.ID,
			Name:          model.Name,
			DisplayName:   model.DisplayName,
			Provider:      model.Provider,
			Metadata:      model.Metadata,
			Description:   model.Description,
			Capabilities:  model.Capabilities,
			ContextLength: model.ContextLength,
			PricingInfo:   model.PricingInfo,
		}
	}

	return connect.NewResponse(&providerspb.SearchModelsResponse{
		Models:       pbModels,
		TotalCount:   int32(len(pbModels)),
		ProviderName: req.Msg.ProviderName,
	}), nil
}

// AddCustomModel adds a custom model to the database
func (s *Server) AddCustomModel(ctx context.Context, req *connect.Request[providerspb.AddCustomModelRequest]) (*connect.Response[providerspb.AddCustomModelResponse], error) {
	if req.Msg.ProviderName == "" || req.Msg.ModelName == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provider_name and model_name are required"))
	}

	// Check if model already exists
	exists, err := s.customModelsRepo.Exists(ctx, req.Msg.ProviderName, req.Msg.ModelName)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to check if model exists: %w", err))
	}
	if exists {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("model %s already exists for provider %s", req.Msg.ModelName, req.Msg.ProviderName))
	}

	// Create custom model
	model := &custom_models.CustomModel{
		ProviderName:  req.Msg.ProviderName,
		ModelName:     req.Msg.ModelName,
		DisplayName:   req.Msg.DisplayName,
		ModelMetadata: convertMetadataToInterface(req.Msg.ModelMetadata),
		Source:        custom_models.ModelSource(req.Msg.Source),
		IsActive:      true,
	}

	if err := s.customModelsRepo.Create(ctx, model); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to create custom model: %w", err))
	}

	return connect.NewResponse(&providerspb.AddCustomModelResponse{
		Model: convertToProtoModel(model),
	}), nil
}

// ListCustomModels lists all custom models, optionally filtered by provider
func (s *Server) ListCustomModels(ctx context.Context, req *connect.Request[providerspb.ListCustomModelsRequest]) (*connect.Response[providerspb.ListCustomModelsResponse], error) {
	var models []*custom_models.CustomModel
	var err error

	if req.Msg.ProviderName != "" {
		if req.Msg.ActiveOnly {
			models, err = s.customModelsRepo.ListActiveByProvider(ctx, req.Msg.ProviderName)
		} else {
			models, err = s.customModelsRepo.ListByProvider(ctx, req.Msg.ProviderName)
		}
	} else {
		models, err = s.customModelsRepo.List(ctx)
		// Filter by active if requested
		if req.Msg.ActiveOnly && err == nil {
			activeModels := make([]*custom_models.CustomModel, 0, len(models))
			for _, m := range models {
				if m.IsActive {
					activeModels = append(activeModels, m)
				}
			}
			models = activeModels
		}
	}

	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to list custom models: %w", err))
	}

	// Convert to protobuf models
	pbModels := make([]*providerspb.CustomModel, len(models))
	for i, model := range models {
		pbModels[i] = convertToProtoModel(model)
	}

	return connect.NewResponse(&providerspb.ListCustomModelsResponse{
		Models:     pbModels,
		TotalCount: int32(len(pbModels)),
	}), nil
}

// DeleteCustomModel removes a custom model
func (s *Server) DeleteCustomModel(ctx context.Context, req *connect.Request[providerspb.DeleteCustomModelRequest]) (*connect.Response[providerspb.DeleteCustomModelResponse], error) {
	if req.Msg.Id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}

	if err := s.customModelsRepo.Delete(ctx, req.Msg.Id); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to delete custom model: %w", err))
	}

	return connect.NewResponse(&providerspb.DeleteCustomModelResponse{
		Success: true,
		Message: "Custom model deleted successfully",
	}), nil
}

// UpdateCustomModel updates a custom model's metadata
func (s *Server) UpdateCustomModel(ctx context.Context, req *connect.Request[providerspb.UpdateCustomModelRequest]) (*connect.Response[providerspb.UpdateCustomModelResponse], error) {
	if req.Msg.Id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}

	// Get existing model
	model, err := s.customModelsRepo.GetByID(ctx, req.Msg.Id)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get custom model: %w", err))
	}

	// Update fields
	if req.Msg.DisplayName != "" {
		model.DisplayName = req.Msg.DisplayName
	}
	if req.Msg.ModelMetadata != nil {
		model.ModelMetadata = convertMetadataToInterface(req.Msg.ModelMetadata)
	}
	model.IsActive = req.Msg.IsActive

	if err := s.customModelsRepo.Update(ctx, model); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to update custom model: %w", err))
	}

	return connect.NewResponse(&providerspb.UpdateCustomModelResponse{
		Model: convertToProtoModel(model),
	}), nil
}

// GetCustomModel retrieves a specific custom model
func (s *Server) GetCustomModel(ctx context.Context, req *connect.Request[providerspb.GetCustomModelRequest]) (*connect.Response[providerspb.GetCustomModelResponse], error) {
	if req.Msg.Id == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("id is required"))
	}

	model, err := s.customModelsRepo.GetByID(ctx, req.Msg.Id)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get custom model: %w", err))
	}

	return connect.NewResponse(&providerspb.GetCustomModelResponse{
		Model: convertToProtoModel(model),
	}), nil
}

// Helper functions

func convertToProtoModel(model *custom_models.CustomModel) *providerspb.CustomModel {
	return &providerspb.CustomModel{
		Id:            model.ID,
		ProviderName:  model.ProviderName,
		ModelName:     model.ModelName,
		DisplayName:   model.DisplayName,
		ModelMetadata: convertMetadataToString(model.ModelMetadata),
		Source:        string(model.Source),
		IsActive:      model.IsActive,
		CreatedAt:     model.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		UpdatedAt:     model.UpdatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
}

func convertMetadataToString(metadata map[string]interface{}) map[string]string {
	result := make(map[string]string, len(metadata))
	for k, v := range metadata {
		result[k] = fmt.Sprintf("%v", v)
	}
	return result
}

func convertMetadataToInterface(metadata map[string]string) map[string]interface{} {
	result := make(map[string]interface{}, len(metadata))
	for k, v := range metadata {
		result[k] = v
	}
	return result
}

// CreateServerWithContext initializes the ModelDiscoveryService with dependencies from context
func CreateServerWithContext(ctx context.Context) (*Server, error) {
	// Get database from context
	dbAny := ctx.Value(contextkeys.PrimaryDB)
	if dbAny == nil {
		return nil, fmt.Errorf("primary database not found in context")
	}
	db, ok := dbAny.(*sqlx.DB)
	if !ok {
		return nil, fmt.Errorf("invalid database type in context")
	}

	// Initialize repositories
	customModelsRepo := custom_models.NewRepository(db)
	providerRepo := provider_config.NewRepository(db)

	// Initialize model discovery service
	discoveryService := model_discovery.NewService()

	return NewServer(discoveryService, customModelsRepo, providerRepo), nil
}

func (s *Server) FileDescriptor() protoreflect.FileDescriptor {
	return providerspb.File_everstack_providers_model_discovery_proto
}

func (s *Server) AppName() string {
	return modeldiscoveryconnect.ModelDiscoveryServiceName
}

func (s *Server) MethodPrefix() string {
	return "/" + modeldiscoveryconnect.ModelDiscoveryServiceName + "/"
}
