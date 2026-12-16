package v1

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/google/uuid"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type machineRPCServer struct {
	server           *Server
	connect, gateway http.Handler
}

func machineTransports(t *testing.T, s *Server) machineRPCServer {
	t.Helper()
	_, h := s.RegisterConnectServer()
	gw := runtime.NewServeMux()
	require.NoError(t, s.RegisterGateway(t.Context(), gw, "", nil))
	return machineRPCServer{s, h, gw}
}

func (m machineMethod) request(t *testing.T, target machineTarget, alias bool) (proto.Message, string) {
	t.Helper()
	request := m.input.New()
	sandboxID := target.id
	if alias {
		sandboxID = "alias-" + sandboxID
	}
	fields := map[string]string{
		"sandbox_id": sandboxID, "session_id": "sid-" + target.id,
		"agent_id": target.agent, "trooper_id": target.trooper, "id": target.agent,
		"checkpoint_id": "cp-" + target.id, "project_id": "project-" + target.id,
		"task_id": "task-" + target.id, "request_id": "start-" + target.id,
		"user_id": "user", "token_id": "token", "lang": "python", "op": "diagnostics",
	}
	if m.name == "DeleteTrooper" {
		fields["id"] = target.trooper
	}
	if m.name == "UpdateSandboxAccess" {
		fields["op"] = "desktop/enable"
	}
	if m.name == "ComputerUse" {
		fields["op"] = "desktop/start"
	}
	if m.name == "RecreateSandbox" {
		fields["session_id"] = "unused"
	}
	if m.name == "CreateCron" || m.name == "CreateWebhook" {
		delete(fields, "sandbox_id")
	}
	path := m.path
	for i := 0; i < request.Descriptor().Fields().Len(); i++ {
		f := request.Descriptor().Fields().Get(i)
		name := string(f.Name())
		switch {
		case name == "port":
			request.Set(f, protoreflect.ValueOfInt32(3000))
		case name == "key_id" || (name == "id" && f.Kind() == protoreflect.Int64Kind):
			request.Set(f, protoreflect.ValueOfInt64(int64(target.number)))
		case fields[name] != "" && f.Kind() == protoreflect.StringKind:
			request.Set(f, protoreflect.ValueOfString(fields[name]))
		default:
			continue
		}
		value := fmt.Sprint(request.Get(f).Interface())
		path = strings.NewReplacer("{"+name+"}", value, "{"+name+"=**}", value).Replace(path)
	}
	require.NotContains(t, path, "{")
	return request.Interface(), path
}

type rpcStatus struct {
	connect, rest int
	grpc          codes.Code
}

func (r machineRPCServer) call(t *testing.T, ctx context.Context, op machineMethod, target machineTarget, alias bool) rpcStatus {
	t.Helper()
	msg, path := op.request(t, target, alias)
	return r.callRequest(t, ctx, op, msg, path)
}

func (r machineRPCServer) callRequest(t *testing.T, ctx context.Context, op machineMethod, msg proto.Message, path string) rpcStatus {
	t.Helper()
	data, err := protojson.Marshal(msg)
	require.NoError(t, err)
	call := func(h http.Handler, method, path string) int {
		req := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	result := rpcStatus{connect: call(r.connect, "POST", "/"+r.server.AppName()+"/"+op.name), rest: call(r.gateway, op.method, path)}
	for _, method := range pb.AgentsService_ServiceDesc.Methods {
		if method.MethodName == op.name {
			_, err := method.Handler(&GrpcServer{base: r.server}, ctx, func(v any) error {
				proto.Merge(v.(proto.Message), msg)
				return nil
			}, nil)
			result.grpc = status.Code(err)
			return result
		}
	}
	t.Fatalf("missing gRPC method %s", op.name)
	return result
}

func (m machineMethod) blocked(code codes.Code) rpcStatus {
	want := rpcStatus{runtime.HTTPStatusFromCode(code), runtime.HTTPStatusFromCode(code), code}
	switch m.name {
	case "ProvisionAgent", "SleepAgent", "WakeAgent":
		// Only implemented by Connect. The grpc-gateway uses the native wrapper.
		want.rest, want.grpc = http.StatusNotImplemented, codes.Unimplemented
	}
	return want
}

func TestProductionMachineTransports(t *testing.T) {
	s, tenant, targets := productionRPCFixture(t)
	server := machineTransports(t, s)
	methods := machineMethods(t)
	store := s.sandboxApps.Projects
	other := uuid.NewString()
	member := machineCallers[2].context(t.Context(), tenant)
	for _, op := range methods {
		t.Run(op.name, func(t *testing.T) {
			for _, target := range targets {
				s.sandboxApps.Projects = nil
				s.sandboxMgr.SetProductionPolicy(nil)
				legacy := server.call(t, member, op, target, false)
				outside := &projects.Store{Instances: projects.Instances{other: {}}}
				s.sandboxApps.Projects = outside
				s.sandboxMgr.SetProductionPolicy(outside)
				require.Equal(t, legacy, server.call(t, member, op, target, false), "unlisted instance without a hosting DB")
				s.sandboxApps.Projects = store
				s.sandboxMgr.SetProductionPolicy(store)
				require.NotEqual(t, 403, legacy.connect)
				for _, actor := range machineCallers {
					ctx := actor.context(t.Context(), tenant)
					want := op.blocked(codes.PermissionDenied)
					if actor.production && (op.action != destroyMachine || actor.remove) {
						want = legacy
					}
					require.Equalf(t, want, server.call(t, ctx, op, target, false), "%s %s", actor.name, target.id)
				}
				switch op.name {
				case "UpdateAgent", "DeleteAgent", "DeleteTrooper", "ProvisionAgent", "SleepAgent", "WakeAgent",
					"ProvisionTrooper", "SleepTrooper", "WakeTrooper":
					alternate := target
					alternate.agent = target.agent[:4] + "-" + target.agent[4:]
					alternate.trooper = target.trooper[:4] + "-" + target.trooper[4:]
					var canonical bool
					require.NoError(t, store.DB.Get(&canonical, `SELECT $1::uuid=$2::uuid`, alternate.agent, target.agent))
					require.True(t, canonical)
					require.Equal(t, op.blocked(codes.PermissionDenied), server.call(t, member, op, alternate, false), "alternate UUID")
				}
				if op.input.Descriptor().Fields().ByName("sandbox_id") != nil {
					require.Equal(t, op.blocked(codes.PermissionDenied), server.call(t, member, op, target, true), "alias")
				}
				ctx := machineCallers[2].context(t.Context(), other)
				missing := machineTarget{"absent", uuid.NewString(), uuid.NewString(), 9}
				require.Equal(t, server.call(t, ctx, op, missing, false), server.call(t, ctx, op, target, false), "foreign instance")
			}
		})
	}
	_, err := store.DB.Exec(`DELETE FROM hosting_placements`)
	require.NoError(t, err)
	for _, op := range methods {
		have := server.call(t, member, op, targets[0], false)
		s.sandboxApps.Projects = nil
		require.Equal(t, server.call(t, member, op, targets[0], false), have, op.name)
		s.sandboxApps.Projects = store
	}
	_, err = store.DB.Exec(`ALTER TABLE hosting_placements RENAME TO unavailable_placements`)
	require.NoError(t, err)
	for _, op := range methods {
		require.Equal(t, op.blocked(codes.Unavailable), server.call(t, member, op, targets[1], false), op.name)
	}
}
