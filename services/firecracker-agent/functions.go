package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/everstacklabs/everstack/internal/functions/isolation"
	"github.com/everstacklabs/everstack/internal/functions/isolation/envmanager"
	"github.com/everstacklabs/everstack/internal/functions/isolation/fnexec"
	"github.com/everstacklabs/everstack/internal/sandbox"
	fcpb "github.com/everstacklabs/everstack/pkg/grpc/everstack/firecracker/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	defaultFnTimeoutMS = 30000
	defaultFnMemoryMB  = 512
	defaultFnVCPUs     = 1.0
)

// InvokeFunction runs an isolated function inside a persistent environment.
func (s *AgentServer) InvokeFunction(ctx context.Context, req *fcpb.InvokeFunctionRequest) (*fcpb.InvokeFunctionResult, error) {
	if req == nil {
		return nil, fmt.Errorf("invoke_function: request is nil")
	}
	if s.funcEnvs == nil {
		return nil, status.Error(codes.Unavailable, "function runtime not ready")
	}

	runtime := isolation.Runtime(req.Runtime)
	if !fnexec.SupportsRuntime(runtime) {
		return &fcpb.InvokeFunctionResult{
			Success:   false,
			Error:     fmt.Sprintf("unsupported runtime: %q", req.Runtime),
			ErrorType: string(isolation.ErrorTypeRuntime),
		}, nil
	}

	timeoutMS := int(req.TimeoutMs)
	if timeoutMS <= 0 {
		timeoutMS = defaultFnTimeoutMS
	}
	memoryMB := req.MemoryMb
	if memoryMB <= 0 {
		memoryMB = defaultFnMemoryMB
	}
	vcpus := req.Vcpus
	if vcpus <= 0 {
		vcpus = defaultFnVCPUs
	}
	networkMode := req.NetworkMode
	if networkMode == "" {
		networkMode = string(isolation.NetworkDeny)
	}

	execReq := isolation.ExecutionRequest{
		RequestID:    req.RequestId,
		FunctionID:   req.FunctionId,
		TenantID:     req.TenantId,
		Runtime:      runtime,
		Code:         req.Code,
		Packages:     req.Packages,
		TimeoutMS:    timeoutMS,
		MemoryMB:     int(memoryMB),
		VCPUs:        int(vcpus),
		NetworkMode:  isolation.NetworkMode(networkMode),
		AllowedHosts: req.AllowedHosts,
	}
	if req.ArgsJson != "" {
		var args map[string]interface{}
		if err := json.Unmarshal([]byte(req.ArgsJson), &args); err != nil {
			return &fcpb.InvokeFunctionResult{
				Success:   false,
				Error:     fmt.Sprintf("invalid args_json: %v", err),
				ErrorType: string(isolation.ErrorTypeRuntime),
			}, nil
		}
		execReq.Arguments = args
	}

	envKey := req.EnvKey
	if envKey == "" {
		envKey = fmt.Sprintf("%s:%s:%s", req.TenantId, req.FunctionId, req.Runtime)
	}

	spec := envmanager.EnvSpec{
		Runtime:      runtime,
		MemoryMB:     memoryMB,
		VCPUs:        vcpus,
		NetworkMode:  sandbox.NetworkMode(networkMode),
		AllowedHosts: req.AllowedHosts,
		TenantID:     req.TenantId,
		FunctionID:   req.FunctionId,
	}
	result, coldStart, err := s.funcEnvs.Invoke(ctx, envKey, spec, execReq)
	if err != nil {
		return nil, fmt.Errorf("node %s: invoke function failed: %w", s.nodeName, err)
	}
	return executionResultToProto(result, coldStart), nil
}

func executionResultToProto(r *isolation.ExecutionResult, coldStart bool) *fcpb.InvokeFunctionResult {
	if r == nil {
		return &fcpb.InvokeFunctionResult{
			Success:   false,
			Error:     "nil execution result",
			ErrorType: string(isolation.ErrorTypeRuntime),
			ColdStart: coldStart,
		}
	}
	out := &fcpb.InvokeFunctionResult{
		Success:    r.Success,
		Stdout:     r.Stdout,
		Stderr:     r.Stderr,
		Error:      r.Error,
		ErrorType:  string(r.ErrorType),
		DurationMs: r.DurationMS,
		ColdStart:  coldStart,
	}
	if r.Result != nil {
		if encoded, err := json.Marshal(r.Result); err == nil {
			out.ResultJson = string(encoded)
		}
	}
	return out
}
