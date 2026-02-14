package v1

import (
	"context"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	sshpkg "github.com/everstacklabs/everstack/internal/ssh"
)

// SetSSHConfig sets the SSH key store and proxy on the server.
func (s *Server) SetSSHConfig(keyStore *sshpkg.KeyStore, proxy *sshpkg.Proxy, host string, port int) {
	s.sshKeyStore = keyStore
	s.sshProxy = proxy
	s.sshHost = host
	s.sshPort = port
}

// AddSSHKey uploads a user's SSH public key.
func (s *Server) AddSSHKey(ctx context.Context, req *connect.Request[agentspb.AddSSHKeyRequest]) (*connect.Response[agentspb.AddSSHKeyResponse], error) {
	if s.sshKeyStore == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSSHNotConfigured)
	}

	msg := req.Msg
	if msg.Name == "" || msg.PublicKey == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("name and public_key are required"))
	}

	tenantID := req.Header().Get("x-tenant-id")
	userID := req.Header().Get("x-user-id")
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing x-tenant-id or x-user-id"))
	}

	key, err := s.sshKeyStore.AddKey(ctx, userID, tenantID, msg.Name, msg.PublicKey)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.AddSSHKeyResponse{
		Key: sshKeyToProto(key),
	}), nil
}

// ListSSHKeys lists SSH keys for the current user.
func (s *Server) ListSSHKeys(ctx context.Context, req *connect.Request[agentspb.ListSSHKeysRequest]) (*connect.Response[agentspb.ListSSHKeysResponse], error) {
	if s.sshKeyStore == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSSHNotConfigured)
	}

	tenantID := req.Header().Get("x-tenant-id")
	userID := req.Header().Get("x-user-id")
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing x-tenant-id or x-user-id"))
	}

	keys, err := s.sshKeyStore.ListKeys(ctx, userID, tenantID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var pbKeys []*agentspb.SSHKey
	for _, k := range keys {
		pbKeys = append(pbKeys, sshKeyToProto(&k))
	}

	return connect.NewResponse(&agentspb.ListSSHKeysResponse{
		Keys: pbKeys,
	}), nil
}

// DeleteSSHKey removes an SSH key.
func (s *Server) DeleteSSHKey(ctx context.Context, req *connect.Request[agentspb.DeleteSSHKeyRequest]) (*connect.Response[agentspb.DeleteSSHKeyResponse], error) {
	if s.sshKeyStore == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSSHNotConfigured)
	}

	tenantID := req.Header().Get("x-tenant-id")
	userID := req.Header().Get("x-user-id")
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing x-tenant-id or x-user-id"))
	}

	if err := s.sshKeyStore.DeleteKey(ctx, req.Msg.KeyId, tenantID, userID); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.DeleteSSHKeyResponse{
		Success: true,
	}), nil
}

// GrantSandboxSSHAccess grants a user SSH access to a sandbox.
func (s *Server) GrantSandboxSSHAccess(ctx context.Context, req *connect.Request[agentspb.GrantSandboxSSHAccessRequest]) (*connect.Response[agentspb.GrantSandboxSSHAccessResponse], error) {
	if s.sshKeyStore == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSSHNotConfigured)
	}

	msg := req.Msg
	if msg.SandboxId == "" || msg.UserId == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("sandbox_id and user_id are required"))
	}

	tenantID := req.Header().Get("x-tenant-id")
	grantedBy := req.Header().Get("x-user-id")
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(grantedBy) == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing x-tenant-id or x-user-id"))
	}

	if err := s.sshKeyStore.GrantAccess(ctx, msg.SandboxId, msg.UserId, tenantID, grantedBy); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.GrantSandboxSSHAccessResponse{
		Success: true,
	}), nil
}

// RevokeSandboxSSHAccess revokes SSH access.
func (s *Server) RevokeSandboxSSHAccess(ctx context.Context, req *connect.Request[agentspb.RevokeSandboxSSHAccessRequest]) (*connect.Response[agentspb.RevokeSandboxSSHAccessResponse], error) {
	if s.sshKeyStore == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, ErrSSHNotConfigured)
	}

	msg := req.Msg
	tenantID := req.Header().Get("x-tenant-id")
	if strings.TrimSpace(tenantID) == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, fmt.Errorf("missing x-tenant-id"))
	}

	if err := s.sshKeyStore.RevokeAccess(ctx, msg.SandboxId, msg.UserId, tenantID); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&agentspb.RevokeSandboxSSHAccessResponse{
		Success: true,
	}), nil
}

// GetSandboxSSHInfo returns SSH connection info for a sandbox.
func (s *Server) GetSandboxSSHInfo(ctx context.Context, req *connect.Request[agentspb.GetSandboxSSHInfoRequest]) (*connect.Response[agentspb.GetSandboxSSHInfoResponse], error) {
	if s.sshProxy == nil {
		return connect.NewResponse(&agentspb.GetSandboxSSHInfoResponse{
			Enabled: false,
		}), nil
	}

	sandboxID := req.Msg.SandboxId
	if sandboxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, ErrSandboxIDRequired)
	}

	return connect.NewResponse(&agentspb.GetSandboxSSHInfoResponse{
		Enabled:          true,
		Host:             s.sshHost,
		Port:             int32(s.sshPort),
		ConnectionString: fmt.Sprintf("ssh %s@%s -p %d", sandboxID, s.sshHost, s.sshPort),
		HostFingerprint:  s.sshProxy.Fingerprint(),
	}), nil
}

// ─── Helpers ────────────────────────────────────────────────────────────

func sshKeyToProto(k *sshpkg.UserSSHKey) *agentspb.SSHKey {
	pb := &agentspb.SSHKey{
		Id:          k.ID,
		Name:        k.Name,
		Fingerprint: k.Fingerprint,
		KeyType:     k.KeyType,
	}
	if k.CreatedAt != "" {
		if t, err := time.Parse(time.RFC3339Nano, k.CreatedAt); err == nil {
			pb.CreatedAt = timestamppb.New(t)
		}
	}
	if k.LastUsedAt != nil {
		if t, err := time.Parse(time.RFC3339Nano, *k.LastUsedAt); err == nil {
			pb.LastUsedAt = timestamppb.New(t)
		}
	}
	return pb
}
