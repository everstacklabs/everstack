package v1

import (
	"database/sql"
	"errors"
	"testing"

	"connectrpc.com/connect"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	functionspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"github.com/lib/pq"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestClassicFunctionTransportPreservesInvalidArgument(t *testing.T) {
	err := functionConnectToGRPCStatus(connect.NewError(connect.CodeInvalidArgument, errors.New("bad network mode")))
	if status.Code(err) != codes.InvalidArgument || status.Convert(err).Message() != "bad network mode" {
		t.Fatalf("converted error = %v", err)
	}
}

func TestValidateIsolatedNetwork(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		hosts    []string
		wantMode string
		wantCode connect.Code
	}{
		{name: "default deny", wantMode: "deny"},
		{name: "allow", mode: "allow", wantMode: "allow"},
		{name: "hostname ip and cidr", mode: "whitelist", hosts: []string{"pypi.org", "192.0.2.1", "2001:db8::/32"}, wantMode: "whitelist"},
		{name: "unknown", mode: "open", wantCode: connect.CodeInvalidArgument},
		{name: "empty whitelist", mode: "whitelist", wantCode: connect.CodeInvalidArgument},
		{name: "scheme", mode: "whitelist", hosts: []string{"https://pypi.org"}, wantCode: connect.CodeInvalidArgument},
		{name: "path", mode: "whitelist", hosts: []string{"pypi.org/simple"}, wantCode: connect.CodeInvalidArgument},
		{name: "wildcard", mode: "whitelist", hosts: []string{"*.example.com"}, wantCode: connect.CodeInvalidArgument},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mode, err := validateIsolatedNetwork(&functionspb.IsolatedConfig{NetworkMode: test.mode, AllowedHosts: test.hosts})
			if test.wantCode != 0 {
				if connect.CodeOf(err) != test.wantCode {
					t.Fatalf("error = %v, code = %v", err, connect.CodeOf(err))
				}
				return
			}
			if err != nil || mode != test.wantMode {
				t.Fatalf("mode = %q, err = %v", mode, err)
			}
		})
	}
}

func functionModelWithNetwork() *functionsquery.FunctionReadModel {
	return &functionsquery.FunctionReadModel{
		ID: "function-a", TenantID: "tenant-a", Name: "fn", Mode: "isolated", Enabled: true,
		Runtime: sql.NullString{String: "python3", Valid: true}, Code: sql.NullString{String: "pass", Valid: true},
		NetworkMode: sql.NullString{String: "whitelist", Valid: true}, AllowedHosts: pq.StringArray{"pypi.org"},
	}
}

func TestFunctionResponseIncludesStoredNetworkPolicy(t *testing.T) {
	function := readModelToProto(functionModelWithNetwork())
	if function.GetIsolated().GetNetworkMode() != "whitelist" || len(function.GetIsolated().GetAllowedHosts()) != 1 {
		t.Fatalf("isolated response = %+v", function.GetIsolated())
	}
}

func TestCreateAndUpdateFallbacksReturnFullFunction(t *testing.T) {
	created := createResponseFallback("function-a", "tenant-a", &functionspb.CreateFunctionRequest{
		Name: "fn", Description: stringPointer("description"), Mode: functionspb.ExecutionMode_EXECUTION_MODE_ISOLATED,
		Isolated:  &functionspb.IsolatedConfig{Runtime: "nodejs20", Code: "export default () => 1", DockerHost: "tcp://legacy:2375"},
		TimeoutMs: int32Pointer(3000), MemoryMb: int32Pointer(512), MaxRetries: int32Pointer(2),
	})
	if created.GetName() != "fn" || created.GetDescription() != "description" || created.GetIsolated().GetCode() == "" || created.GetIsolated().GetDockerHost() != "" || created.GetTimeoutMs() != 3000 || !created.GetEnabled() {
		t.Fatalf("create fallback = %+v", created)
	}
	updated := updateResponseFallback(created, &functionspb.UpdateFunctionRequest{
		Name: stringPointer("renamed"), Enabled: boolPointer(false),
		Isolated: &functionspb.IsolatedConfig{Runtime: "nodejs20", Code: "export default () => 2", DockerHost: "tcp://legacy:2375", NetworkMode: "allow"},
	})
	if updated.GetName() != "renamed" || updated.GetEnabled() || updated.GetIsolated().GetCode() != "export default () => 2" || updated.GetIsolated().GetDockerHost() != "" || updated.GetIsolated().GetNetworkMode() != "allow" {
		t.Fatalf("update fallback = %+v", updated)
	}
}

func stringPointer(value string) *string { return &value }
func int32Pointer(value int32) *int32    { return &value }
func boolPointer(value bool) *bool       { return &value }
