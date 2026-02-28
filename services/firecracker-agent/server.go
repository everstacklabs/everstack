package main

import (
	"context"
	"fmt"
	"time"

	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/firecracker"
)

// AgentServer implements the Firecracker Agent gRPC service.
// It wraps the existing FirecrackerBackend and exposes it over gRPC,
// allowing the gateway to manage VMs on remote hosts.
type AgentServer struct {
	backend  *firecracker.FirecrackerBackend
	nodeName string
}

// NewAgentServer creates a new agent server wrapping the Firecracker backend.
func NewAgentServer(backend *firecracker.FirecrackerBackend, nodeName string) *AgentServer {
	return &AgentServer{
		backend:  backend,
		nodeName: nodeName,
	}
}

// CreateSandbox provisions a new Firecracker microVM.
// Maps to sandbox.Backend.Create().
func (s *AgentServer) CreateSandbox(ctx context.Context, id string, config sandbox.InstanceConfig) (*sandbox.Instance, error) {
	inst, err := s.backend.Create(ctx, id, config)
	if err != nil {
		return nil, fmt.Errorf("node %s: create failed: %w", s.nodeName, err)
	}
	return inst, nil
}

// Exec runs a command inside a running microVM.
// Maps to sandbox.Backend.Exec().
func (s *AgentServer) Exec(ctx context.Context, id string, req sandbox.ExecRequest) (*sandbox.ExecResult, error) {
	return s.backend.Exec(ctx, id, req)
}

// WriteFile writes content to a file inside the microVM.
// Maps to sandbox.Backend.WriteFile().
func (s *AgentServer) WriteFile(ctx context.Context, id string, path string, content []byte) error {
	return s.backend.WriteFile(ctx, id, path, content)
}

// ReadFile reads content from a file inside the microVM.
// Maps to sandbox.Backend.ReadFile().
func (s *AgentServer) ReadFile(ctx context.Context, id string, path string) ([]byte, error) {
	return s.backend.ReadFile(ctx, id, path)
}

// ListFiles lists directory contents inside the microVM.
// Maps to sandbox.Backend.ListFiles().
func (s *AgentServer) ListFiles(ctx context.Context, id string, path string) ([]sandbox.FileInfo, error) {
	return s.backend.ListFiles(ctx, id, path)
}

// DestroySandbox tears down a microVM and cleans up all resources.
// Maps to sandbox.Backend.Destroy().
func (s *AgentServer) DestroySandbox(ctx context.Context, id string) error {
	return s.backend.Destroy(ctx, id)
}

// Status returns the current state of a microVM.
// Maps to sandbox.Backend.Status().
func (s *AgentServer) Status(ctx context.Context, id string) (*sandbox.Instance, error) {
	return s.backend.Status(ctx, id)
}

// Healthy checks if the Firecracker backend is operational.
// Maps to sandbox.Backend.Healthy().
func (s *AgentServer) Healthy(ctx context.Context) error {
	return s.backend.Healthy(ctx)
}

// Stats returns resource usage for a running microVM.
// Maps to sandbox.Backend.Stats().
func (s *AgentServer) Stats(ctx context.Context, id string) (*sandbox.ContainerStats, error) {
	return s.backend.Stats(ctx, id)
}

// ListSandboxes returns all VMs managed by this agent.
// Maps to sandbox.Backend.List().
func (s *AgentServer) ListSandboxes(ctx context.Context) ([]*sandbox.Instance, error) {
	return s.backend.List(ctx)
}

// NodeInfo returns metadata about this agent's host node.
func (s *AgentServer) NodeInfo() NodeInfoResponse {
	return NodeInfoResponse{
		NodeName:  s.nodeName,
		Backend:   s.backend.Name(),
		Timestamp: time.Now(),
	}
}

// NodeInfoResponse contains metadata about the agent's host node.
type NodeInfoResponse struct {
	NodeName  string    `json:"node_name"`
	Backend   string    `json:"backend"`
	Timestamp time.Time `json:"timestamp"`
}
