package v1

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/github"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/memory"
	sandboxlc "github.com/everstacklabs/everstack/internal/orchestrator/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox"
	sandboxcp "github.com/everstacklabs/everstack/internal/sandbox/controlplane"
	"github.com/everstacklabs/everstack/internal/telemetry"
	attrs "github.com/everstacklabs/everstack/internal/telemetry/attributes"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/protobuf/proto"
)

func sandboxGitAdmissionError(err error) error {
	code := connect.CodeInvalidArgument
	if errors.Is(err, sandbox.ErrPrivateRepoPlan) || errors.Is(err, github.ErrRepositoryAccess) {
		code = connect.CodePermissionDenied
	}
	return connect.NewError(code, err)
}

// CreateSandbox implements AgentsServiceHandler.CreateSandbox via ConnectRPC.
func (s *Server) CreateSandbox(ctx context.Context, req *connect.Request[agentspb.CreateSandboxRequest]) (*connect.Response[agentspb.CreateSandboxResponse], error) {
	msg := req.Msg
	// Diagnostic: log every CreateSandbox entry so we can tell from the
	// gateway log alone whether the handler is being reached vs hanging in
	// an interceptor / middleware. Includes tenant + template so we can
	// correlate with the FE network panel.
	logger.WithFields(
		"request_tenant_id", msg.GetTenantId(),
		"session_id", msg.GetSessionId(),
		"template_id", msg.GetTemplateId(),
		"image", msg.GetImage(),
	).Info("CreateSandbox: handler entered")

	sessionID := msg.GetSessionId()
	if sessionID == "" {
		sessionID = "manual_" + uuid.New().String()
	}
	logger.WithFields("sandbox_id", "sbx_"+sessionID).Info("CreateSandbox: resolving tenant")
	tenantID, tenantErr := s.resolveTenantID(ctx, msg.GetTenantId())
	var fingerprint string
	if msg.GetRequestId() != "" {
		if tenantErr != nil {
			return nil, tenantErr
		}
		if !s.LifecycleRepoEnabled() {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("request_id requires the sandbox reconciler"))
		}
		key, err := uuid.Parse(msg.GetRequestId())
		if err != nil || msg.GetSessionId() != "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("provide a UUID request_id and omit session_id"))
		}
		identity := sha256.Sum256([]byte(tenantID + "\x00" + s.resolveUserID(ctx) + "\x00" + key.String()))
		sessionID = fmt.Sprintf("request_%x", identity[:16])
		wire, err := proto.MarshalOptions{Deterministic: true}.Marshal(msg)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		fingerprint = fmt.Sprintf("%x", sha256.Sum256(wire))
		existing, err := s.lifecycleRepo.GetByID(ctx, "sbx_"+sessionID)
		if err == nil {
			if existing.TenantID != tenantID || existing.CreateFingerprint != fingerprint {
				return nil, connect.NewError(connect.CodeAlreadyExists, sandboxlc.ErrIdentityConflict)
			}
			return createRowResponse(existing), nil
		}
		if !errors.Is(err, sandboxlc.ErrNotFound) {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}
	if store := s.productionProjects().For(tenantID); store != nil && len(msg.GetMounts()) > 0 {
		if tenantErr != nil {
			return nil, tenantErr
		}
		var ids []string
		for _, m := range msg.GetMounts() {
			if id, managed := sandbox.ManagedVolumeID(tenantID, m.GetType(), m.GetBucket(), m.GetSubpath()); managed {
				ids = append(ids, id)
			}
		}
		if err := store.CheckVolumeMounts(ctx, nil, tenantID, "sbx_"+sessionID, ids); err != nil {
			return nil, productionError(err)
		}
	}
	logger.WithFields("tenant_id", tenantID, "session_id", sessionID).Info("CreateSandbox: tenant resolved, building config")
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
	if class := msg.GetMachineClass(); class != "" && !s.sandboxMgr.SupportsMachineClass(class) {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unsupported sandbox machine class %q", class))
	}
	if err := sandbox.ValidateUserSandboxIdentity(sessionID, msg.GetName()); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := validateSandboxName(msg.GetName()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.sandboxMgr.RequireSandboxBilling(tenantID); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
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

	if id := msg.GetCodingAgent(); id != "" {
		agent := sandbox.GetCodingAgent(id)
		if agent == nil {
			err := connect.NewError(connect.CodeInvalidArgument, errUnknownCodingAgent(id))
			if !sandbox.CodingAgentsEnabled() {
				err = connect.NewError(connect.CodeFailedPrecondition, errCodingAgentsUnavailable)
			}
			telemetry.RecordError(span, err)
			return nil, err
		}
		cfg.CodingAgent = agent.ID
		span.SetAttributes(attribute.String("sandbox.coding_agent", agent.ID))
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
	if msg.GetDiskMb() >= 64 && msg.GetDiskMb() <= sandbox.MaxSandboxDiskMB {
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
	// Daytona-style minute intervals (canonical; win over the legacy
	// day/second fields when both are supplied). Zero semantics are
	// per-field, documented on the proto.
	if v := msg.GetAutoStopInterval(); v != 0 {
		mins := int(v)
		if mins < 0 {
			mins = 0 // negative request = auto-stop disabled
		}
		cfg.AutoStopMinutes = &mins
	}
	if v := msg.GetAutoArchiveInterval(); v != 0 {
		mins := int(v)
		if mins < 0 {
			mins = 0
		}
		cfg.AutoArchiveMinutes = &mins
	}
	if msg.AutoDeleteInterval != nil {
		mins := int(msg.GetAutoDeleteInterval())
		if mins < -1 {
			mins = -1
		}
		cfg.AutoDeleteMinutes = &mins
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
	if msg.GetGitInstallationId() != 0 {
		cfg.GitInstallationID = msg.GetGitInstallationId()
	}
	cfg.SSHEnabled = msg.GetSshEnabled()
	if reqLabels := msg.GetLabels(); len(reqLabels) > 0 {
		cfg.Labels = reqLabels
	}
	// Auto-lifecycle intervals. Use proto defaults if not supplied:
	// archive after 7 days, never auto-delete (-1).
	cfg.AutoArchiveAfterDays = int(msg.GetAutoArchiveAfterDays())
	if cfg.AutoArchiveAfterDays == 0 && msg.GetAutoArchiveAfterDays() == 0 {
		cfg.AutoArchiveAfterDays = 7 // server-side default
	}
	cfg.AutoDeleteAfterDays = int(msg.GetAutoDeleteAfterDays())
	if msg.GetAutoDeleteAfterDays() == 0 {
		cfg.AutoDeleteAfterDays = -1 // 0 in proto means "not set" for this field; -1 = never
	}

	// If snapshot_id is specified, resolve the snapshot's base_image and
	// use it as the sandbox image. This gives the sandbox the pre-baked
	// environment from the snapshot without needing explicit image knowledge.
	if snapID := msg.GetSnapshotId(); snapID != "" && s.snapshotRepo != nil {
		snapImage, snapErr := s.snapshotRepo.ImageForSnapshot(ctx, tenantID, snapID)
		if snapErr != nil {
			err := connect.NewError(connect.CodeInvalidArgument,
				fmt.Errorf("snapshot_id %q: %w", snapID, snapErr))
			return nil, err
		}
		cfg.Image = snapImage
		cfg.SnapshotID = snapID
	}

	if len(msg.GetNetworkAllowCidrs()) > 0 && !msg.GetNetworkBlockAll() {
		err := connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("network_allow_cidrs requires network_block_all=true"))
		telemetry.RecordError(span, err)
		return nil, err
	}
	if msg.GetNetworkBlockAll() {
		allowCIDRs, cidrErr := sandbox.NormalizeNetworkAllowCIDRs(msg.GetNetworkAllowCidrs())
		if cidrErr != nil {
			err := connect.NewError(connect.CodeInvalidArgument, cidrErr)
			telemetry.RecordError(span, err)
			return nil, err
		}
		cfg.NetworkBlockAll = true
		cfg.NetworkAllowCIDRs = allowCIDRs
	}

	// Managed keys are sealed until the gateway enrolls the guest.
	if tsKey := strings.TrimSpace(msg.GetTailscaleAuthKey()); tsKey != "" {
		if err := s.checkTailnetPlan(ctx, tenantID); err != nil {
			return nil, err
		}
		if !sandbox.ValidTailnetKey(tsKey) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("provide a Tailscale auth key"))
		}
		if cfg.NetworkBlockAll || (cfg.NetworkMode != "" && cfg.NetworkMode != "allow") {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Tailscale requires internet access"))
		}
		if err := s.sandboxMgr.StoreTailnetKey(&cfg, tenantID, sessionID, tsKey); err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, err)
		}
	}

	// Storage mounts: serialize to JSON and inject as env var.
	if protoMounts := msg.GetMounts(); len(protoMounts) > 0 {
		mounts := make([]sandbox.StorageMountConfig, 0, len(protoMounts))
		for _, m := range protoMounts {
			mountType := strings.ToLower(strings.TrimSpace(m.GetType()))
			bucket := strings.TrimSpace(m.GetBucket())
			// everstack-volume (bucket = volume_id) is rewritten into a
			// concrete, credentialed r2 mount against the tenant's own bucket,
			// with a tenant-isolation check. Invalid mount arguments fail the
			// request; a volume not owned by this tenant is dropped
			// (resolveVolumeMount returns false), never mounted.
			if mountType == "everstack-volume" {
				if bucket == "" {
					return nil, connect.NewError(connect.CodeInvalidArgument, sandboxcp.ErrVolumeIDRequired)
				}
				mountPath, pathErr := sandboxcp.NormalizeVolumeMountPath(m.GetMountPath())
				if pathErr != nil {
					return nil, connect.NewError(connect.CodeInvalidArgument, pathErr)
				}
				if rewritten, ok := s.resolveVolumeMount(ctx, tenantID, bucket, mountPath, m.GetReadOnly()); ok {
					mounts = append(mounts, rewritten)
				}
				continue
			}
			switch mountType {
			case "s3", "r2", "gcs", "azure":
			default:
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unsupported storage mount type %q", m.GetType()))
			}
			if bucket == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("storage mount bucket is required"))
			}
			mountPath, pathErr := sandboxcp.NormalizeVolumeMountPath(m.GetMountPath())
			if pathErr != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, pathErr)
			}
			subPath, subPathErr := sandboxcp.NormalizeVolumeSubPath(m.GetSubpath())
			if subPathErr != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, subPathErr)
			}
			mounts = append(mounts, sandbox.StorageMountConfig{
				Type:      mountType,
				Bucket:    bucket,
				MountPath: mountPath,
				Endpoint:  strings.TrimSpace(m.GetEndpoint()),
				SubPath:   subPath,
				ReadOnly:  m.GetReadOnly(),
			})
		}
		if mountJSON, merr := json.Marshal(mounts); merr == nil {
			if cfg.EnvVars == nil {
				cfg.EnvVars = make(map[string]string)
			}
			cfg.EnvVars["SANDBOX_MOUNTS_JSON"] = string(mountJSON)
			cfg.StorageMounts = mounts
		}
	}

	// Opt this sandbox into desktop operations. Managed guests launch on demand.
	if msg.GetComputerUse() {
		if cfg.EnvVars == nil {
			cfg.EnvVars = make(map[string]string)
		}
		cfg.EnvVars["SANDBOX_COMPUTER_USE"] = "1"
		cfg.ComputerUse = true
	}
	if err := sandbox.ValidateUserSandboxIdentity(sessionID, cfg.Name); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	// The async lifecycle path writes directly to the reconciler repository
	// instead of passing through SandboxManager.GetOrCreate. Apply the same
	// tenant caps and managed fixed-size policy before a pending allocation is
	// accepted so API clients cannot bypass the priced machine catalog.
	cfg = s.sandboxMgr.ClampToGlobalLimitsForTenant(cfg, tenantID)
	if err := s.sandboxMgr.ValidateSandboxMachineProfile(cfg, tenantID); err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := s.sandboxMgr.ValidateGitImport(ctx, tenantID, cfg); err != nil {
		return nil, sandboxGitAdmissionError(err)
	}
	admissionCtx, admissionCancel := context.WithTimeout(ctx, 3*time.Second)
	defer admissionCancel()
	if fingerprint == "" {
		if err := s.sandboxMgr.RequireConcurrentSandboxSlot(admissionCtx, tenantID, ""); err != nil {
			telemetry.RecordError(span, err)
			if errors.Is(err, sandbox.ErrConcurrentSandboxLimit) {
				return nil, connect.NewError(connect.CodeResourceExhausted, err)
			}
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if err := s.sessionIDAvailableToTenant(admissionCtx, sessionID, tenantID); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}

	}

	s.injectPortExposureDomain(&cfg)

	// Async reconciler path: when the lifecycle repo is wired, write a
	// pending DB row and return immediately. The reconciler picks the
	// row up on the next 200ms tick, drives it through creating →
	// running, and the FE sees the transition via SSE (phase 2) or the
	// existing list polling (phase 1). No sync RPC, no 90s timeout, no
	// deadlock surface.
	//
	// See docs/design/sandbox-reconciler.md.
	if s.LifecycleRepoEnabled() {
		return s.createSandboxAsync(ctx, span, sessionID, tenantID, cfg, msg.GetMachineClass(), fingerprint)
	}

	// Sync path: blocks until the backend reports the sandbox is running.
	// context.WithoutCancel keeps tracing/auth values but discards the
	// client's deadline + cancel; we add our own upper bound so a wedged
	// firecracker-agent gRPC call can't pin the RPC indefinitely.
	//
	// 90s budget. Typical cold-boot on fcagent is <30s. The previous
	// 5-min ceiling was so generous that "sandbox didn't create" looked
	// indistinguishable from "RPC quietly succeeding eventually" — users
	// gave up before the timeout fired. Cut it to 90s so a real failure
	// surfaces inside the user's attention span; the placeholder DB row
	// (persisted before this call returns) carries any pending state for
	// the polling FE in the meantime.
	createCtx, createCancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer createCancel()
	logger.WithFields("session_id", sessionID, "tenant_id", tenantID, "image", cfg.Image).
		Info("CreateSandbox: calling sandboxMgr.GetOrCreate")
	inst, err := s.sandboxMgr.GetOrCreate(createCtx, sessionID, tenantID, cfg)
	logger.WithFields("session_id", sessionID, "tenant_id", tenantID, "err", fmt.Sprintf("%v", err)).
		Info("CreateSandbox: GetOrCreate returned")
	if err != nil {
		if errors.Is(err, sandbox.ErrProductionForbidden) || errors.Is(err, sandbox.ErrProductionUnavailable) {
			return nil, productionError(err)
		}
		logger.WithFields("error", err.Error()).Error("CreateSandbox: failed to create sandbox")
		telemetry.RecordError(span, err)
		if errors.Is(err, sandbox.ErrTenantPaused) || errors.Is(err, sandbox.ErrSandboxBillingRequired) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if errors.Is(err, sandbox.ErrConcurrentSandboxLimit) {
			return nil, connect.NewError(connect.CodeResourceExhausted, err)
		}
		if errors.Is(err, sandbox.ErrUnsupportedSandboxSize) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		if sandbox.IsValidationError(err) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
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
		Backend:     publicBackendLabel(inst.Backend),
		Image:       inst.Config.Image,
		CreatedAt:   inst.CreatedAt.Format(time.RFC3339),
		ExpiresAt:   inst.ExpiresAt.Format(time.RFC3339),
		Name:        inst.Name,
	}), nil
}

func validateSandboxName(name string) error {
	return sandbox.ValidateSandboxName(name)
}

// createSandboxAsync writes a pending sandbox_instances row and returns
// immediately. The reconciler picks the row up on the next tick and
// drives it through creating → running. The FE sees state changes via
// SSE (phase 2) or list polling (phase 1).
//
// On success the response carries the same shape as the sync path so
// callers don't have to distinguish — the only differences are status
// (always "pending") and an empty container_id at this point.
func (s *Server) createSandboxAsync(
	ctx context.Context,
	span trace.Span,
	sessionID, tenantID string,
	cfg sandbox.SandboxConfig,
	machineClass, fingerprint string,
) (*connect.Response[agentspb.CreateSandboxResponse], error) {
	if s.lifecycleRepo == nil {
		err := connect.NewError(connect.CodeInternal, errors.New("lifecycle repo not configured"))
		telemetry.RecordError(span, err)
		return nil, err
	}

	// Marshal config the same way the legacy persistInstance does so
	// the reconciler reads back identical JSON. Image lives separately
	// in the config so the reconciler step's unmarshalConfig can pick
	// it up.
	// Inject network policy env vars so the sandbox-agent can apply
	// nftables/iptables rules at boot. We merge into EnvVars rather than
	// replacing it so any caller-supplied env vars are preserved.
	envVars := cfg.EnvVars
	if cfg.NetworkBlockAll {
		if envVars == nil {
			envVars = make(map[string]string)
		}
		envVars["SANDBOX_NETWORK_BLOCK_ALL"] = "1"
		if len(cfg.NetworkAllowCIDRs) > 0 {
			envVars["SANDBOX_NETWORK_ALLOW_CIDRS"] = strings.Join(cfg.NetworkAllowCIDRs, ",")
		}
	}

	instCfg := sandbox.InstanceConfig{
		MachineClass:      machineClass,
		OwnerRunID:        uuid.NewString(),
		Image:             cfg.Image,
		CPULimit:          cfg.CPULimit,
		MemoryMB:          cfg.MemoryMB,
		DiskMB:            cfg.DiskMB,
		TimeoutSeconds:    cfg.TimeoutSeconds,
		NetworkMode:       sandbox.NetworkMode(cfg.NetworkMode),
		AllowedHosts:      cfg.AllowedHosts,
		EnvVars:           envVars,
		WorkDir:           "/workspace",
		TenantID:          tenantID,
		SessionID:         sessionID,
		Name:              cfg.Name,
		GitRepoURL:        cfg.GitRepoURL,
		GitBranch:         cfg.GitBranch,
		GitInstallationID: cfg.GitInstallationID,
		SSHEnabled:        cfg.SSHEnabled,
		CodingAgent:       cfg.CodingAgent,
		BrowserSidecar:    cfg.BrowserSidecar,
	}
	configJSON, err := json.Marshal(instCfg)
	if err != nil {
		telemetry.RecordError(span, err)
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("marshal config: %w", err))
	}

	// Marshal labels; default to empty object so the NOT NULL column is satisfied.
	labelsJSON := []byte("{}")
	if reqLabels := cfg.Labels; len(reqLabels) > 0 {
		if b, merr := json.Marshal(reqLabels); merr == nil {
			labelsJSON = b
		}
	}

	// Resolve auto-lifecycle defaults. A value of 0 in the proto for
	// auto_archive_after_days means "not supplied" (proto int32 default);
	// in that case we apply the server-side default of 7 days. For
	// auto_delete_after_days, 0 from proto means "not supplied" and we
	// default to -1 (never). If the caller explicitly set 0 for
	// auto_archive, we treat it as "disabled".
	autoArchiveDays := cfg.AutoArchiveAfterDays
	if autoArchiveDays == 0 {
		autoArchiveDays = 7 // server default: archive after 7 days of sleeping
	}
	autoDeleteDays := cfg.AutoDeleteAfterDays
	if autoDeleteDays == 0 {
		autoDeleteDays = -1 // server default: never auto-delete
	}

	// Daytona-style minute intervals (the canonical columns going
	// forward; the day-granularity fields above are kept in lockstep
	// for legacy readers). auto_stop derives from the legacy
	// idle_retention_seconds knob: 0 = "not supplied" (NULL, plan-tier
	// default applies), negative = disabled, positive = ceiling to
	// whole minutes.
	var autoStopMinutes sql.NullInt64
	if cfg.IdleRetentionSeconds != 0 {
		mins := int64(0) // negative request = never auto-stop
		if cfg.IdleRetentionSeconds > 0 {
			mins = int64((cfg.IdleRetentionSeconds + 59) / 60)
			if mins < 1 {
				mins = 1
			}
		}
		autoStopMinutes = sql.NullInt64{Int64: mins, Valid: true}
	}
	autoArchiveMinutes := sql.NullInt64{Int64: 0, Valid: true}
	if autoArchiveDays > 0 {
		autoArchiveMinutes = sql.NullInt64{Int64: int64(autoArchiveDays) * 1440, Valid: true}
	}
	autoDeleteMinutes := sql.NullInt64{Int64: -1, Valid: true}
	if autoDeleteDays >= 0 {
		autoDeleteMinutes = sql.NullInt64{Int64: int64(autoDeleteDays) * 1440, Valid: true}
	}
	// Explicit minute intervals from the request override the values
	// derived from the legacy fields above.
	if cfg.AutoStopMinutes != nil {
		autoStopMinutes = sql.NullInt64{Int64: int64(*cfg.AutoStopMinutes), Valid: true}
	}
	if cfg.AutoArchiveMinutes != nil {
		autoArchiveMinutes = sql.NullInt64{Int64: int64(*cfg.AutoArchiveMinutes), Valid: true}
	}
	if cfg.AutoDeleteMinutes != nil {
		autoDeleteMinutes = sql.NullInt64{Int64: int64(*cfg.AutoDeleteMinutes), Valid: true}
	}

	now := time.Now()
	row := sandboxlc.Row{
		CreateFingerprint:    fingerprint,
		ID:                   "sbx_" + sessionID,
		TenantID:             tenantID,
		SessionID:            sessionID,
		Status:               sandboxlc.StatePending,
		LifecycleState:       sandboxlc.StatePending,
		DesiredState:         sandboxlc.DesireRunning,
		Backend:              backendNameOrEmpty(s.sandboxMgr),
		Image:                cfg.Image,
		Name:                 cfg.Name,
		Config:               configJSON,
		Labels:               labelsJSON,
		AutoArchiveAfterDays: autoArchiveDays,
		AutoDeleteAfterDays:  autoDeleteDays,
		AutoStopMinutes:      autoStopMinutes,
		AutoArchiveMinutes:   autoArchiveMinutes,
		AutoDeleteMinutes:    autoDeleteMinutes,
		ReconcileAfter:       now,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	insCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	concurrentLimit := s.sandboxMgr.ConcurrentSandboxLimit(tenantID)
	concurrencyScope := s.sandboxMgr.ConcurrencyScope(insCtx, tenantID)
	var admit func(*sql.Tx) error
	if store := s.productionProjects().For(tenantID); store != nil {
		if ids := sandbox.ManagedMounts(tenantID, envVars); len(ids) > 0 {
			admit = func(tx *sql.Tx) error { return store.CheckVolumeMounts(insCtx, tx, tenantID, row.ID, ids) }
		}
	}
	inserted, err := s.lifecycleRepo.InsertPendingWithAdmission(insCtx, row, concurrentLimit, concurrencyScope, admit)
	if errors.Is(err, sandboxlc.ErrTerminalRow) && fingerprint != "" {
		return createRowResponse(inserted), nil
	}
	if errors.Is(err, sandboxlc.ErrTerminalRow) {
		// A previous sandbox with this id terminated; can't resurrect.
		// Append a uniqueness suffix and try once more — most callers
		// use a fresh sessionID per Create so this is rare, but we
		// avoid hard-failing on the user's click.
		row.ID = row.ID + "_" + uuid.New().String()[:6]
		inserted, err = s.lifecycleRepo.InsertPendingWithAdmission(insCtx, row, concurrentLimit, concurrencyScope, admit)
	}
	if err != nil {
		if errors.Is(err, sandbox.ErrProductionForbidden) || errors.Is(err, sandbox.ErrProductionUnavailable) {
			return nil, productionError(err)
		}
		if errors.Is(err, sandboxlc.ErrIdentityConflict) {
			return nil, connect.NewError(connect.CodeAlreadyExists, sandboxlc.ErrIdentityConflict)
		}
		logger.WithFields("sandbox_id", row.ID, "error", err.Error()).
			Error("createSandboxAsync: InsertPending failed")
		telemetry.RecordError(span, err)
		if errors.Is(err, sandbox.ErrConcurrentSandboxLimit) {
			return nil, connect.NewError(connect.CodeResourceExhausted, err)
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	span.SetAttributes(
		attribute.String(attrs.SandboxID, inserted.ID),
		attribute.String(attrs.SandboxBackend, inserted.Backend),
		attribute.String(attrs.SandboxImage, inserted.Image),
		attribute.String(attrs.AgentSessionID, sessionID),
		attribute.String(attrs.TenantID, tenantID),
	)
	telemetry.AddSpanEvent(span, attrs.EventSandboxCreate)

	logger.WithFields(
		"sandbox_id", inserted.ID,
		"session_id", sessionID,
		"tenant_id", tenantID,
	).Info("CreateSandbox: pending row inserted, returning to caller (reconciler will converge)")

	// Auto-grant SSH access to the sandbox creator. The sync path and
	// RecreateSandbox do this after the backend.Create returns; the
	// async path needs the same grant or every sandbox the FE creates
	// surfaces "SSH: unavailable" until the user manually runs
	// GrantSandboxSSHAccess. The grant table is independent of the
	// sandbox runtime — writing it here, before the reconciler has
	// driven the row to running, is fine because GetSandboxSSHInfo
	// only reads the grant after confirming the sandbox is running.
	if s.sshKeyStore != nil {
		userID := s.resolveUserID(ctx)
		if err := s.sshKeyStore.GrantAccess(ctx, inserted.ID, userID, tenantID, userID); err != nil {
			logger.WithFields(
				"sandbox_id", inserted.ID,
				"user_id", userID,
				"tenant_id", tenantID,
				"error", err.Error(),
			).Warn("createSandboxAsync: failed to auto-grant SSH access")
		} else {
			logger.WithFields(
				"sandbox_id", inserted.ID,
				"user_id", userID,
			).Info("createSandboxAsync: auto-granted SSH access")
		}
	}

	return createRowResponse(inserted), nil
}

func createRowResponse(inserted sandboxlc.Row) *connect.Response[agentspb.CreateSandboxResponse] {
	return connect.NewResponse(&agentspb.CreateSandboxResponse{
		Id:          inserted.ID,
		SessionId:   inserted.SessionID,
		TenantId:    inserted.TenantID,
		ContainerId: inserted.ContainerID.String,
		Status:      string(inserted.Status),
		Backend:     publicBackendLabel(inserted.Backend),
		Image:       inserted.Image,
		CreatedAt:   inserted.CreatedAt.Format(time.RFC3339),
		ExpiresAt:   "",
		Name:        inserted.Name,
	})
}

func backendNameOrEmpty(m *sandbox.SandboxManager) string {
	if m == nil {
		return ""
	}
	return m.BackendName()
}

// RecreateSandbox implements AgentsServiceHandler.RecreateSandbox via ConnectRPC.
func (s *Server) RecreateSandbox(ctx context.Context, req *connect.Request[agentspb.RecreateSandboxRequest]) (*connect.Response[agentspb.CreateSandboxResponse], error) {
	msg := req.Msg
	// Tenant id comes from context, not the request body. The earlier shape
	// here ("prefer body, fall back to context") let a caller recreate a
	// sandbox belonging to another tenant by setting tenant_id in the
	// request — the same body-trust pattern that produced the 2026-05-06
	// cross-tenant incident. resolveTenantID drops the body arg on the floor
	// and refuses to fall back unless there is exactly one organization in
	// the entire DB (genuinely single-tenant self-hosted).
	tenantID, err := s.resolveTenantID(ctx, msg.GetTenantId())
	if err != nil {
		return nil, err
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
	source, ok := s.sandboxMgr.GetBySandboxIDOrNameScoped(msg.GetSandboxId(), tenantID)
	if !ok || source == nil {
		dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		source, err = s.sandboxMgr.LookupInstanceByIDFromDBScoped(dbCtx, msg.GetSandboxId(), tenantID)
	}
	if err != nil || source == nil {
		connErr := connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
		telemetry.RecordError(span, connErr)
		return nil, connErr
	}
	if err := validateSandboxName(source.Name); err != nil {
		connErr := connect.NewError(connect.CodeInvalidArgument, err)
		telemetry.RecordError(span, connErr)
		return nil, connErr
	}
	if err := s.sandboxMgr.RequireSandboxBilling(tenantID); err != nil {
		connErr := mapLifecycleError(err)
		telemetry.RecordError(span, connErr)
		return nil, connErr
	}
	if err := s.sandboxMgr.RequireConcurrentSandboxSlot(ctx, tenantID, ""); err != nil {
		connErr := mapLifecycleError(err)
		telemetry.RecordError(span, connErr)
		return nil, connErr
	}
	if err := s.sessionIDAvailableToTenant(ctx, sessionID, tenantID); err != nil {
		connErr := connect.NewError(connect.CodeInvalidArgument, err)
		telemetry.RecordError(span, connErr)
		return nil, connErr
	}
	inst, err := s.lifecycleService().Recreate(ctx, sandboxcp.RecreateRequest{
		SandboxID: source.ID,
		SessionID: sessionID,
		TenantID:  tenantID,
	})
	if err != nil {
		logger.WithFields("error", err.Error()).Error("RecreateSandbox: failed to recreate sandbox")
		telemetry.RecordError(span, err)
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, mapLifecycleError(err)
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
		Backend:     publicBackendLabel(inst.Backend),
		Image:       inst.Config.Image,
		CreatedAt:   inst.CreatedAt.Format(time.RFC3339),
		ExpiresAt:   inst.ExpiresAt.Format(time.RFC3339),
		Name:        inst.Name,
	}), nil
}

func (s *Server) ListSandboxMachines(ctx context.Context, _ *connect.Request[agentspb.ListSandboxMachinesRequest]) (*connect.Response[agentspb.ListSandboxMachinesResponse], error) {
	tenant, err := s.resolveTenantID(ctx, "")
	if err != nil {
		return nil, err
	}
	out := &agentspb.ListSandboxMachinesResponse{}
	if !s.sandboxMgr.SupportsMachineClass(sandbox.LinuxCPUClass) {
		return connect.NewResponse(out), nil
	}
	sizes, custom := s.sandboxMgr.MachineSizes(tenant)
	machine := &agentspb.SandboxMachineClass{Id: sandbox.LinuxCPUClass, GuestOs: "linux", CustomSizes: custom}
	for _, size := range sizes {
		machine.Sizes = append(machine.Sizes, &agentspb.SandboxMachineSize{Id: size.ID, CpuLimit: size.CPU, MemoryMb: size.MemoryMB, DiskMb: size.DiskMB})
	}
	f := sandbox.CapabilitiesForBackend(s.sandboxMgr.Backend()).Features
	machine.Capabilities = []string{"exec", "files"}
	for _, capability := range []struct {
		name      string
		supported bool
	}{
		{"persistent_shell", f.PersistentShell},
		{"ssh", f.SSH},
		{"port_exposure", f.PortExposure},
		{"volumes", f.Volumes},
		{"computer_use", f.ComputerUse},
		{"workspace_snapshot", f.WorkspaceSnapshot},
	} {
		if capability.supported {
			machine.Capabilities = append(machine.Capabilities, capability.name)
		}
	}
	out.Machines = append(out.Machines, machine)
	return connect.NewResponse(out), nil
}

// ListSandboxTemplates implements AgentsServiceHandler.ListSandboxTemplates via ConnectRPC.
func (s *Server) ListSandboxTemplates(_ context.Context, _ *connect.Request[agentspb.ListSandboxTemplatesRequest]) (*connect.Response[agentspb.ListSandboxTemplatesResponse], error) {
	templates := sandbox.ListTemplates()
	out := make([]*agentspb.SandboxTemplate, 0, len(templates))
	for _, t := range templates {
		out = append(out, sandboxTemplateToProto(t))
	}
	agents := sandbox.ListCodingAgents()
	agentsOut := make([]*agentspb.SandboxCodingAgent, 0, len(agents))
	for _, a := range agents {
		agentsOut = append(agentsOut, sandboxCodingAgentToProto(a))
	}
	return connect.NewResponse(&agentspb.ListSandboxTemplatesResponse{
		Templates:    out,
		CodingAgents: agentsOut,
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
		pgStore, err := memory.NewPgVectorStore(s.db)
		if err != nil {
			logger.WithFields("error", err.Error()).Error("SetupMemory: store creation failed")
			telemetry.RecordError(span, err)
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		memStore := memory.NewTracedVectorStore(pgStore)

		s.memoryStore = memStore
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

var errCodingAgentsUnavailable = errors.New("coding agents are not available on this gateway")

func errUnknownCodingAgent(id string) error {
	return fmt.Errorf("unknown coding agent: %s", id)
}

func sandboxCodingAgentToProto(a sandbox.CodingAgent) *agentspb.SandboxCodingAgent {
	return &agentspb.SandboxCodingAgent{
		Id:                  a.ID,
		Name:                a.Name,
		Vendor:              a.Vendor,
		Description:         a.Description,
		Command:             a.Command,
		Icon:                a.Icon,
		LoginHint:           a.LoginHint,
		ApiKeyEnv:           a.APIKeyEnv,
		DocsUrl:             a.DocsURL,
		RecommendedMemoryMb: a.RecommendedMemoryMB,
	}
}
