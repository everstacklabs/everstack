package v1

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	retention "github.com/everstacklabs/everstack/internal/retention/settings"
	configpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/config/v1"
)

func (s *Server) SetRetentionStore(store *retention.Store) { s.retention = store }

func retentionResponse(settings retention.Settings) *connect.Response[configpb.DataRetentionSettings] {
	return connect.NewResponse(&configpb.DataRetentionSettings{
		OrganizationId:             settings.Scope.OrganizationID,
		InstanceId:                 settings.Scope.InstanceID,
		Organization:               &configpb.DataRetentionSetting{ZeroDataRetention: settings.Organization.Enabled, Version: settings.Organization.Version},
		Instance:                   &configpb.DataRetentionSetting{ZeroDataRetention: settings.Instance.Enabled, Version: settings.Instance.Version},
		EffectiveZeroDataRetention: settings.Enabled(),
		CanManage:                  settings.CanManage,
	})
}

func retentionError(err error) error {
	switch {
	case errors.Is(err, retention.ErrOwner), errors.Is(err, retention.ErrMember):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, retention.ErrScope):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, retention.ErrVersion):
		return connect.NewError(connect.CodeAborted, err)
	default:
		return connect.NewError(connect.CodeUnavailable, errors.New("data retention settings are unavailable"))
	}
}

func (s *Server) GetDataRetention(ctx context.Context, _ *connect.Request[configpb.GetDataRetentionRequest]) (*connect.Response[configpb.DataRetentionSettings], error) {
	if s.retention == nil {
		return nil, retentionError(retention.ErrScope)
	}
	settings, err := s.retention.Settings(ctx)
	if err != nil {
		return nil, retentionError(err)
	}
	return retentionResponse(settings), nil
}

func (s *Server) UpdateDataRetention(ctx context.Context, req *connect.Request[configpb.UpdateDataRetentionRequest]) (*connect.Response[configpb.DataRetentionSettings], error) {
	if s.retention == nil {
		return nil, retentionError(retention.ErrScope)
	}
	if req.Msg.Scope != configpb.DataRetentionScope_DATA_RETENTION_SCOPE_ORGANIZATION && req.Msg.Scope != configpb.DataRetentionScope_DATA_RETENTION_SCOPE_INSTANCE {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("select organization or instance scope"))
	}
	if req.Msg.ExpectedVersion < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("expected_version must be nonnegative"))
	}
	settings, err := s.retention.Update(ctx, req.Msg.Scope == configpb.DataRetentionScope_DATA_RETENTION_SCOPE_ORGANIZATION, req.Msg.ZeroDataRetention, req.Msg.ExpectedVersion)
	if err != nil {
		return nil, retentionError(err)
	}
	return retentionResponse(settings), nil
}
