package v1

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/memory"
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/telemetry"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"go.opentelemetry.io/otel/attribute"
)

// CreateSandbox implements AgentsServiceHandler.CreateSandbox via ConnectRPC.
func (s *Server) CreateSandbox(ctx context.Context, req *connect.Request[agentspb.CreateSandboxRequest]) (*connect.Response[agentspb.CreateSandboxResponse], error) {
	msg := req.Msg
	sessionID := msg.GetSessionId()
	if sessionID == "" {
		sessionID = "manual_" + uuid.New().String()
	}
	tenantID, _ := s.resolveTenantID(ctx, msg.GetTenantId())
	spanCtx, span := telemetry.StartSandboxCreateSpan(ctx, sessionID, "", "",
		telemetry.WithTenantID(tenantID),
	)
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventSandboxCreate)
	if s.sandboxMgr == nil {
		err := connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
		telemetry.RecordError(span, err)
		return nil, err
	}

	// Start from template config if provided, otherwise use defaults
	var cfg sandbox.SandboxConfig
	if msg.GetTemplateId() != "" {
		span.SetAttributes(attribute.String("sandbox.template_id", msg.GetTemplateId()))
		t := sandbox.GetTemplate(msg.GetTemplateId())
		if t == nil {
			err := connect.NewError(connect.CodeInvalidArgument, errUnknownTemplate(msg.GetTemplateId()))
			telemetry.RecordError(span, err)
			return nil, err
		}
		cfg = sandbox.TemplateToSandboxConfig(t)
	} else {
		cfg = sandbox.DefaultSandboxConfig()
		cfg.Enabled = true
	}

	// Override template defaults with explicit request fields
	if msg.GetImage() != "" {
		cfg.Image = msg.GetImage()
	}
	if msg.GetCpuLimit() > 0 && msg.GetCpuLimit() <= 8 {
		cfg.CPULimit = msg.GetCpuLimit()
	}
	if msg.GetMemoryMb() >= 64 && msg.GetMemoryMb() <= 8192 {
		cfg.MemoryMB = msg.GetMemoryMb()
	}
	if msg.GetDiskMb() >= 64 && msg.GetDiskMb() <= 10240 {
		cfg.DiskMB = msg.GetDiskMb()
	}
	if msg.GetTimeoutSeconds() >= 30 && msg.GetTimeoutSeconds() <= 3600 {
		cfg.TimeoutSeconds = int(msg.GetTimeoutSeconds())
	}
	switch msg.GetNetworkMode() {
	case "deny", "whitelist", "allow":
		cfg.NetworkMode = msg.GetNetworkMode()
	}
	if msg.GetIdleRetentionSeconds() != 0 {
		cfg.IdleRetentionSeconds = int(msg.GetIdleRetentionSeconds())
	}
	if msg.GetName() != "" {
		cfg.Name = msg.GetName()
	}
	if msg.GetGitRepoUrl() != "" {
		cfg.GitRepoURL = msg.GetGitRepoUrl()
	}
	if msg.GetGitBranch() != "" {
		cfg.GitBranch = msg.GetGitBranch()
	}
	if msg.GetGitInstallationId() > 0 {
		cfg.GitInstallationID = msg.GetGitInstallationId()
	}
	cfg.SSHEnabled = msg.GetSshEnabled()

	s.injectPortExposureDomain(&cfg)

	// Sync path: blocks until the backend reports the sandbox is running.
	// The async variant (GetOrCreateAsync) is kept in the manager but not
	// wired here — first prod testing showed sandboxes sticking in a
	// pending state because the detached goroutine wasn't completing
	// reliably. Revisit once we have logs from a reproduction.
	//
	// context.WithoutCancel keeps tracing/auth values but discards the
	// client's deadline + cancel. We must add our own upper bound,
	// otherwise a wedged firecracker-agent gRPC call (or any backend
	// hang) leaves the RPC running forever — the in-memory placeholder
	// stays "pending" indefinitely and the FE shows a row that never
	// resolves. 5 min is generous: typical cold-boot is <30s.
	createCtx, createCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer createCancel()
	inst, err := s.sandboxMgr.GetOrCreate(createCtx, sessionID, tenantID, cfg)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("CreateSandbox: failed to create sandbox")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	span.SetAttributes(
		attribute.String(attrs.SandboxID, inst.ID),
		attribute.String(attrs.SandboxBackend, inst.Backend),
		attribute.String(attrs.SandboxImage, inst.Config.Image),
		attribute.String(attrs.AgentSessionID, sessionID),
		attribute.String(attrs.TenantID, tenantID),
	)
	telemetry.AddSpanEvent(span, attrs.EventSandboxReady, attribute.String("sandbox.status", string(inst.Status)))

	// Auto-grant SSH access to the sandbox creator
	if s.sshKeyStore != nil {
		userID := s.resolveUserID(ctx)
		if err := s.sshKeyStore.GrantAccess(ctx, inst.ID, userID, tenantID, userID); err != nil {
			logger.WithFields("sandbox_id", inst.ID, "user_id", userID, "tenant_id", tenantID, "error", err.Error()).
				Warn("CreateSandbox: failed to auto-grant SSH access")
		} else {
			logger.WithFields("sandbox_id", inst.ID, "user_id", userID).
				Info("CreateSandbox: auto-granted SSH access")
		}
	}

	return connect.NewResponse(&agentspb.CreateSandboxResponse{
		Id:          inst.ID,
		SessionId:   sessionID,
		TenantId:    tenantID,
		ContainerId: inst.ContainerID,
		Status:      string(inst.Status),
		Backend:     inst.Backend,
		Image:       inst.Config.Image,
		CreatedAt:   inst.CreatedAt.Format(time.RFC3339),
		ExpiresAt:   inst.ExpiresAt.Format(time.RFC3339),
		Name:        inst.Name,
	}), nil
}

// RecreateSandbox implements AgentsServiceHandler.RecreateSandbox via ConnectRPC.
func (s *Server) RecreateSandbox(ctx context.Context, req *connect.Request[agentspb.RecreateSandboxRequest]) (*connect.Response[agentspb.CreateSandboxResponse], error) {
	msg := req.Msg
	tenantID := msg.GetTenantId()
	if tenantID == "" {
		tenantID = contextkeys.GetTenantID(ctx)
	}
	if tenantID == "" {
		tenantID = contextkeys.ExtractTenantID(ctx)
	}

	sessionID := msg.GetSessionId()
	if sessionID == "" {
		sessionID = "manual_" + uuid.New().String()
	}
	spanCtx, span := telemetry.StartSandboxCreateSpan(ctx, sessionID, msg.GetSandboxId(), "",
		telemetry.WithTenantID(tenantID),
	)
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventSandboxCreate)
	if msg.GetSandboxId() == "" {
		err := connect.NewError(connect.CodeInvalidArgument, errSandboxIDRequired)
		telemetry.RecordError(span, err)
		return nil, err
	}
	if s.sandboxMgr == nil {
		err := connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
		telemetry.RecordError(span, err)
		return nil, err
	}
	// Load the expired instance's config from DB
	instCfg, _, err := s.sandboxMgr.GetInstanceConfig(ctx, msg.GetSandboxId())
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeNotFound, err)
	}

	sandboxCfg := sandbox.SandboxConfig{
		Enabled:        true,
		Image:          instCfg.Image,
		CPULimit:       instCfg.CPULimit,
		MemoryMB:       instCfg.MemoryMB,
		DiskMB:         instCfg.DiskMB,
		TimeoutSeconds: instCfg.TimeoutSeconds,
		NetworkMode:    string(instCfg.NetworkMode),
		AllowedHosts:   instCfg.AllowedHosts,
		EnvVars:        instCfg.EnvVars,
	}

	// Same hard 5-min bound as CreateSandbox above — see the comment there.
	recreateCtx, recreateCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
	defer recreateCancel()
	inst, err := s.sandboxMgr.GetOrCreate(recreateCtx, sessionID, tenantID, sandboxCfg)
	if err != nil {
		logger.WithFields("error", err.Error()).Error("RecreateSandbox: failed to recreate sandbox")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	span.SetAttributes(
		attribute.String(attrs.SandboxID, inst.ID),
		attribute.String(attrs.SandboxBackend, inst.Backend),
		attribute.String(attrs.SandboxImage, inst.Config.Image),
		attribute.String(attrs.AgentSessionID, sessionID),
		attribute.String(attrs.TenantID, tenantID),
	)
	telemetry.AddSpanEvent(span, attrs.EventSandboxReady, attribute.String("sandbox.status", string(inst.Status)))

	// Auto-grant SSH access to the sandbox creator
	if s.sshKeyStore != nil {
		userID := s.resolveUserID(ctx)
		if err := s.sshKeyStore.GrantAccess(ctx, inst.ID, userID, tenantID, userID); err != nil {
			logger.WithFields("sandbox_id", inst.ID, "user_id", userID, "tenant_id", tenantID, "error", err.Error()).
				Warn("RecreateSandbox: failed to auto-grant SSH access")
		}
	}

	return connect.NewResponse(&agentspb.CreateSandboxResponse{
		Id:          inst.ID,
		SessionId:   sessionID,
		TenantId:    tenantID,
		ContainerId: inst.ContainerID,
		Status:      string(inst.Status),
		Backend:     inst.Backend,
		Image:       inst.Config.Image,
		CreatedAt:   inst.CreatedAt.Format(time.RFC3339),
		ExpiresAt:   inst.ExpiresAt.Format(time.RFC3339),
		Name:        inst.Name,
	}), nil
}

// ListSandboxTemplates implements AgentsServiceHandler.ListSandboxTemplates via ConnectRPC.
func (s *Server) ListSandboxTemplates(_ context.Context, _ *connect.Request[agentspb.ListSandboxTemplatesRequest]) (*connect.Response[agentspb.ListSandboxTemplatesResponse], error) {
	templates := sandbox.ListTemplates()
	out := make([]*agentspb.SandboxTemplate, 0, len(templates))
	for _, t := range templates {
		out = append(out, sandboxTemplateToProto(t))
	}
	return connect.NewResponse(&agentspb.ListSandboxTemplatesResponse{
		Templates: out,
	}), nil
}

// GetSandboxTemplate implements AgentsServiceHandler.GetSandboxTemplate via ConnectRPC.
func (s *Server) GetSandboxTemplate(_ context.Context, req *connect.Request[agentspb.GetSandboxTemplateRequest]) (*connect.Response[agentspb.GetSandboxTemplateResponse], error) {
	t := sandbox.GetTemplate(req.Msg.GetTemplateId())
	if t == nil {
		return nil, connect.NewError(connect.CodeNotFound, errTemplateNotFound)
	}
	return connect.NewResponse(&agentspb.GetSandboxTemplateResponse{
		Template: sandboxTemplateToProto(*t),
	}), nil
}

// SetupMemory implements AgentsServiceHandler.SetupMemory via ConnectRPC.
func (s *Server) SetupMemory(ctx context.Context, _ *connect.Request[agentspb.SetupMemoryRequest]) (*connect.Response[agentspb.SetupMemoryResponse], error) {
	spanCtx, span := telemetry.StartGatewaySpan(ctx, "agents.memory.setup")
	ctx = spanCtx
	defer span.End()
	telemetry.AddSpanEvent(span, attrs.EventRequestReceived)

	if s.db == nil {
		err := connect.NewError(connect.CodeUnavailable, errDatabaseNotAvailable)
		telemetry.RecordError(span, err)
		return nil, err
	}

	if err := memory.EnsurePgVector(ctx, s.db); err != nil {
		logger.WithFields("error", err.Error()).Error("SetupMemory: pgvector setup failed")
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	// Create the store and wire it up if not already done
	if s.memoryStore == nil {
		memStore, err := memory.NewPgVectorStore(s.db)
		if err != nil {
			logger.WithFields("error", err.Error()).Error("SetupMemory: store creation failed")
			telemetry.RecordError(span, err)
			return nil, connect.NewError(connect.CodeInternal, err)
		}

		if s.engine != nil {
			memEmbedder := memory.NewEmbedder(s.engine.GetRegistry(), s.engine.GetRouter())
			s.SetMemoryBackend(memStore, memEmbedder)
		} else {
			s.memoryStore = memStore
		}
	}
	span.SetAttributes(attribute.String("memory.backend", "pgvector"))
	telemetry.AddSpanEvent(span, attrs.EventRequestComplete)

	return connect.NewResponse(&agentspb.SetupMemoryResponse{
		Success: true,
		Message: "pgvector memory backend initialized",
		Backend: "pgvector",
	}), nil
}

// ── helpers ─────────────────────────────────────────────────────────

func sandboxTemplateToProto(t sandbox.Template) *agentspb.SandboxTemplate {
	return &agentspb.SandboxTemplate{
		Id:             t.ID,
		Name:           t.Name,
		Slug:           t.Slug,
		Description:    t.Description,
		Icon:           t.Icon,
		IconColor:      t.IconColor,
		Image:          t.Image,
		CpuLimit:       t.CPULimit,
		MemoryMb:       int64(t.MemoryMB),
		DiskMb:         int64(t.DiskMB),
		TimeoutSeconds: int32(t.TimeoutSecs),
		NetworkMode:    t.NetworkMode,
		EnvVars:        t.EnvVars,
		WorkDir:        t.WorkDir,
		Tags:           t.Tags,
	}
}

// Sentinel errors for ConnectRPC error responses.
var (
	errSandboxNotEnabled    = fmt.Errorf("sandbox feature is not enabled")
	errSandboxIDRequired    = fmt.Errorf("sandboxId is required")
	errTemplateNotFound     = fmt.Errorf("template not found")
	errDatabaseNotAvailable = fmt.Errorf("database not available")
)

func errUnknownTemplate(id string) error {
	return fmt.Errorf("unknown template: %s", id)
}
