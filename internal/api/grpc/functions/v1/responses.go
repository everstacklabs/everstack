package v1

import (
	"context"
	"reflect"

	"github.com/everstacklabs/everstack/internal/cqrs"
	"github.com/everstacklabs/everstack/internal/query"
	functionsquery "github.com/everstacklabs/everstack/internal/query/handlers/functions"
	functionspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/functions/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func readFunction(ctx context.Context, sys *cqrs.System, id, tenantID string) *functionsquery.FunctionReadModel {
	res, err := sys.QueryBus.Execute(ctx, functionsquery.NewGetFunctionByIDQuery(id, tenantID))
	if err != nil {
		return nil
	}
	if response, ok := res.(*query.Response); ok {
		res = response.Data
	}
	model, _ := res.(*functionsquery.FunctionReadModel)
	return model
}

func createResponseFallback(id, tenantID string, req *functionspb.CreateFunctionRequest) *functionspb.Function {
	now := timestamppb.Now()
	function := &functionspb.Function{
		Id: id, TenantId: tenantID, Name: req.GetName(), Description: req.GetDescription(),
		Mode: req.GetMode(), Parameters: req.GetParameters(), Webhook: req.GetWebhook(), Proxy: req.GetProxy(),
		TimeoutMs: req.GetTimeoutMs(), MemoryMb: req.GetMemoryMb(), MaxRetries: req.GetMaxRetries(),
		Enabled: true, CreatedAt: now, UpdatedAt: now,
	}
	if req.GetIsolated() != nil {
		function.Isolated = proto.Clone(req.GetIsolated()).(*functionspb.IsolatedConfig)
		function.Isolated.DockerHost = ""
		if function.Isolated.NetworkMode == "" {
			function.Isolated.NetworkMode = "deny"
		}
	}
	return function
}

func updateResponseFallback(current *functionspb.Function, req *functionspb.UpdateFunctionRequest) *functionspb.Function {
	updated := proto.Clone(current).(*functionspb.Function)
	if req.Name != nil {
		updated.Name = req.GetName()
	}
	if req.Description != nil {
		updated.Description = req.GetDescription()
	}
	if req.Mode != nil && req.GetMode() != functionspb.ExecutionMode_EXECUTION_MODE_UNSPECIFIED {
		updated.Mode = req.GetMode()
	}
	if req.GetParameters() != nil {
		updated.Parameters = req.GetParameters()
	}
	if req.GetWebhook() != nil {
		updated.Webhook = req.GetWebhook()
	}
	if req.GetProxy() != nil {
		updated.Proxy = req.GetProxy()
	}
	if req.GetIsolated() != nil {
		updated.Isolated = proto.Clone(req.GetIsolated()).(*functionspb.IsolatedConfig)
		updated.Isolated.DockerHost = ""
		if updated.Isolated.NetworkMode == "" {
			if current.GetIsolated() != nil {
				updated.Isolated.NetworkMode = current.GetIsolated().GetNetworkMode()
				updated.Isolated.AllowedHosts = append([]string(nil), current.GetIsolated().GetAllowedHosts()...)
			} else {
				updated.Isolated.NetworkMode = "deny"
			}
		} else if updated.Isolated.NetworkMode == "deny" {
			updated.Isolated.AllowedHosts = nil
		}
	}
	if req.TimeoutMs != nil {
		updated.TimeoutMs = req.GetTimeoutMs()
	}
	if req.MemoryMb != nil {
		updated.MemoryMb = req.GetMemoryMb()
	}
	if req.MaxRetries != nil {
		updated.MaxRetries = req.GetMaxRetries()
	}
	if req.Enabled != nil {
		updated.Enabled = req.GetEnabled()
	}
	updated.UpdatedAt = timestamppb.Now()
	return updated
}

func updateIsVisible(model *functionsquery.FunctionReadModel, req *functionspb.UpdateFunctionRequest) bool {
	if req.Name != nil && model.Name != req.GetName() || req.Description != nil && model.Description.String != req.GetDescription() {
		return false
	}
	if req.Mode != nil && req.GetMode() != functionspb.ExecutionMode_EXECUTION_MODE_UNSPECIFIED && model.Mode != executionModeToString(req.GetMode()) {
		return false
	}
	if req.TimeoutMs != nil && model.TimeoutMs != req.GetTimeoutMs() || req.MemoryMb != nil && model.MemoryMB != req.GetMemoryMb() || req.MaxRetries != nil && model.MaxRetries != req.GetMaxRetries() || req.Enabled != nil && model.Enabled != req.GetEnabled() {
		return false
	}
	if isolated := req.GetIsolated(); isolated != nil {
		mode := isolated.GetNetworkMode()
		hosts := isolated.GetAllowedHosts()
		if mode == "" {
			mode = model.NetworkMode.String
			hosts = model.AllowedHosts
		} else if mode == "deny" {
			hosts = nil
		}
		if model.Runtime.String != isolated.GetRuntime() || model.Code.String != isolated.GetCode() || !reflect.DeepEqual([]string(model.Packages), isolated.GetPackages()) || model.NetworkMode.String != mode || !reflect.DeepEqual([]string(model.AllowedHosts), hosts) {
			return false
		}
	}
	return true
}

func updateRequiresEnvironmentRetirement(current *functionsquery.FunctionReadModel, req *functionspb.UpdateFunctionRequest) bool {
	if current == nil {
		return true
	}
	if req.Mode != nil && req.GetMode() != functionspb.ExecutionMode_EXECUTION_MODE_UNSPECIFIED && current.Mode != executionModeToString(req.GetMode()) {
		return true
	}
	if req.MemoryMb != nil && current.MemoryMB != req.GetMemoryMb() {
		return true
	}
	isolated := req.GetIsolated()
	if isolated == nil {
		return false
	}
	if current.Runtime.String != isolated.GetRuntime() || current.Code.String != isolated.GetCode() || !reflect.DeepEqual([]string(current.Packages), isolated.GetPackages()) {
		return true
	}
	if isolated.GetNetworkMode() == "" {
		return false
	}
	mode := isolated.GetNetworkMode()
	hosts := isolated.GetAllowedHosts()
	if mode == "deny" {
		hosts = nil
	}
	return current.NetworkMode.String != mode || !reflect.DeepEqual([]string(current.AllowedHosts), hosts)
}
