package v1

import (
	"context"
	"sort"
	"strings"

	"connectrpc.com/connect"
	gatewaypb "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
)

// ListModels (Connect) – unary
func (s *Server) ListModels(_ context.Context, _ *connect.Request[gatewaypb.ListModelsRequest]) (*connect.Response[gatewaypb.ListModelsResponse], error) {
	resp := &gatewaypb.ListModelsResponse{}
	if s.cfg != nil {
		byProvider := make(map[string][]string)
		for _, mc := range s.cfg.Models {
			p := strings.ToLower(mc.Provider)
			byProvider[p] = append(byProvider[p], mc.Model...)
		}
		for prov, models := range byProvider {
			resp.Providers = append(resp.Providers, &gatewaypb.ProviderModels{Provider: prov, Models: models})
		}
	}

	sort.Slice(resp.Providers, func(i, j int) bool {
		return resp.Providers[i].Provider < resp.Providers[j].Provider
	})

	return connect.NewResponse(resp), nil
}
