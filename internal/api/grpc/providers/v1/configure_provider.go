package v1

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/services/provider_config"
	providerspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
)

// ConfigureProvider creates or updates a provider configuration
func (s *Server) ConfigureProvider(ctx context.Context, req *connect.Request[providerspb.ConfigureProviderRequest]) (*connect.Response[providerspb.ConfigureProviderResponse], error) {
	// Validate request
	if req.Msg.ProviderName == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("provider_name is required"))
	}
	if len(req.Msg.EnabledModels) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("at least one model must be enabled"))
	}

	// API key is only required for initial configuration
	// For updates, empty API key means "keep existing key"

	// Build configuration request
	configReq := provider_config.ConfigureProviderRequest{
		ProviderName:   req.Msg.ProviderName,
		APIKey:         req.Msg.ApiKey,
		EnabledModels:  req.Msg.EnabledModels,
		CustomSettings: req.Msg.CustomSettings,
	}

	// Set custom base URL if provided
	if req.Msg.CustomBaseUrl != "" {
		configReq.CustomBaseURL = &req.Msg.CustomBaseUrl
	}

	// Configure the provider
	status, err := s.configService.ConfigureProvider(ctx, configReq)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Trigger async YAML sync
	syncTriggered := false
	if s.syncWorker != nil {
		s.syncWorker.TriggerSync()
		syncTriggered = true
	}

	resp := &providerspb.ConfigureProviderResponse{
		Provider:      convertProviderStatus(status),
		SyncTriggered: syncTriggered,
	}

	return connect.NewResponse(resp), nil
}
