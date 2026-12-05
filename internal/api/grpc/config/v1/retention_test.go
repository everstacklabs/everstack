package v1

import (
	"errors"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/retention/settings"
	configpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/config/v1"
)

func TestRetentionManagementRejectsInvalidScopeBeforeStorage(t *testing.T) {
	s := &Server{retention: settings.NewStore(nil, nil, true)}
	for _, req := range []*configpb.UpdateDataRetentionRequest{
		{},
		{Scope: configpb.DataRetentionScope(999)},
		{Scope: configpb.DataRetentionScope_DATA_RETENTION_SCOPE_INSTANCE, ExpectedVersion: -1},
	} {
		if _, err := s.UpdateDataRetention(t.Context(), connect.NewRequest(req)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("got %v", err)
		}
	}
}

func TestRetentionResponseAndErrorContract(t *testing.T) {
	out := retentionResponse(settings.Settings{Scope: settings.Scope{OrganizationID: "org", InstanceID: "instance"}, Organization: settings.Setting{Enabled: true, Version: 3}, Instance: settings.Setting{Version: 2}, CanManage: true}).Msg
	if !out.EffectiveZeroDataRetention || !out.CanManage || out.Instance.ZeroDataRetention || out.Organization.Version != 3 {
		t.Fatalf("response: %v", out)
	}
	for _, tc := range []struct {
		err  error
		code connect.Code
	}{
		{settings.ErrOwner, connect.CodePermissionDenied},
		{settings.ErrMember, connect.CodePermissionDenied},
		{settings.ErrVersion, connect.CodeAborted},
		{settings.ErrScope, connect.CodeFailedPrecondition},
		{errors.New("private-database-details"), connect.CodeUnavailable},
	} {
		if err := retentionError(tc.err); connect.CodeOf(err) != tc.code {
			t.Fatalf("got %v", err)
		}
	}
}
