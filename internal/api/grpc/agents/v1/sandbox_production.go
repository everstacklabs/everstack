package v1

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/httpcors"
	"github.com/everstacklabs/everstack/internal/sandbox"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/tenant"
)

func (s *Server) productionProjects() *projects.Store {
	if s.sandboxApps == nil {
		return nil
	}
	return s.sandboxApps.Projects
}

// Decide where to run the existing ownership check before resolving a name
// or session. With no bound ID, keep the checked path until scope resolves.
func (s *Server) productionRequest(ctx context.Context) bool {
	store := s.productionProjects()
	if store == nil {
		return false
	}
	if cfg := tenant.ConfigFromContext(ctx); cfg != nil && cfg.InstanceID != "" {
		return store.EnabledFor(cfg.InstanceID)
	}
	id := contextkeys.ExtractTenantID(ctx)
	return id == "" || store.EnabledFor(id)
}

func (s *Server) productionOwnerMismatch(id string, inst *sandbox.Instance) bool {
	return s.productionTenantMismatch(id, inst.EffectiveTenantID())
}

func (s *Server) productionTenantMismatch(id, owner string) bool {
	store := s.productionProjects()
	return owner != id && (store.EnabledFor(id) || store.EnabledFor(owner))
}

func productionError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, projects.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	if errors.Is(err, projects.ErrForbidden) {
		return connect.NewError(connect.CodePermissionDenied, projects.ErrForbidden)
	}
	return connect.NewError(connect.CodeUnavailable, errors.New("production access check unavailable"))
}

// WithProductionCookiePolicy preserves the browser origin decision through
// REST and Connect decoding. Only the production check on the resolved
// target consumes it, so reads and unprotected machines are unaffected.
func WithProductionCookiePolicy(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rejectedProductionOrigin(r) {
			r = r.WithContext(projects.DenyProductionWrite(r.Context()))
		}
		next.ServeHTTP(w, r)
	})
}

func rejectedProductionOrigin(r *http.Request) bool {
	status, _ := hostingOrigins.CookieWriteRejection(r, httpcors.WriteGuardOptions{})
	return status != 0
}

func productionHTTPContext(r *http.Request) context.Context {
	ctx := r.Context()
	// Shell and browser WebSockets use GET, but accept input. Apply the
	// same cookie-origin rule as POST without changing the handshake.
	if r.Method == http.MethodGet {
		upgrade := *r
		upgrade.Method = http.MethodPost
		r = &upgrade
	}
	if rejectedProductionOrigin(r) {
		return projects.DenyProductionWrite(ctx)
	}
	return ctx
}

func productionHTTPDenied(w http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	writeHostingError(w, err)
	return true
}

type machineAction uint8

const (
	noMachineWrite machineAction = iota
	changeMachine
	destroyMachine
	recoverMachine
	volumeWrite
)

// All three RPC transports enter the same ownership check. Any operation
// added to a mixed read/write method defaults to a write.
func machineRPC(msg any) machineAction {
	switch m := msg.(type) {
	case *pb.CreateSandboxRequest, *pb.DeleteSandboxVolumeRequest:
		return volumeWrite
	case *pb.TerminateSandboxRequest, *pb.DestroySandboxRequest, *pb.RecreateSandboxRequest,
		*pb.CancelSessionRequest, *pb.CompleteSessionRequest, *pb.DeleteSandboxCheckpointRequest,
		*pb.DeleteSSHKeyRequest, *pb.RevokeSandboxSSHAccessRequest, *pb.RevokeSandboxSSHTokenRequest,
		*pb.DeleteCronRequest, *pb.DeleteWebhookRequest, *pb.UpdateAgentRequest, *pb.DeleteAgentRequest, *pb.DeleteTrooperRequest:
		return destroyMachine
	case *pb.StopSandboxRequest, *pb.ReviveSandboxRequest, *pb.UpdateSandboxAutoIntervalsRequest,
		*pb.ResizeSandboxRequest, *pb.ExposePortRequest, *pb.UnexposePortRequest,
		*pb.ForkSandboxRequest, *pb.CaptureSandboxCheckpointRequest, *pb.RestoreSandboxCheckpointRequest,
		*pb.UpdateSandboxBackupPolicyRequest, *pb.ContentSearchRequest, *pb.GlobalReplaceRequest, *pb.SandboxLSPRequest,
		*pb.GrantSandboxSSHAccessRequest, *pb.CreateSandboxSSHTokenRequest,
		*pb.CreateCronRequest, *pb.UpdateCronRequest, *pb.CreateWebhookRequest,
		*pb.StartSandboxCodingTaskRequest, *pb.ControlSandboxCodingTaskRequest,
		*pb.ProvisionAgentRequest, *pb.SleepAgentRequest, *pb.WakeAgentRequest,
		*pb.ProvisionTrooperRequest, *pb.SleepTrooperRequest, *pb.WakeTrooperRequest:
		return changeMachine
	case *pb.UpdateSandboxAccessRequest:
		if m.GetOp() == "tailscale/status" {
			return noMachineWrite
		}
		return changeMachine
	case *pb.ComputerUseRequest:
		switch m.GetOp() {
		case "desktop/status", "displays", "screenshot":
			return noMachineWrite
		}
		return changeMachine
	}
	return noMachineWrite
}

// id is the canonical owned ID, never a name from the request. Requests
// without a sandbox_id can address a machine through a different resource.
func (s *Server) checkMachineRPC(ctx context.Context, msg any, tenant, id, sessionID string) error {
	store := s.productionProjects()
	if store == nil || (tenant == "" && !s.productionRequest(ctx)) {
		return nil
	}
	action := machineRPC(msg)
	if action == noMachineWrite {
		return nil
	}
	if tenant == "" {
		scope, err := s.resolveSandboxTenantInstanceScope(ctx, "")
		if err != nil {
			return err
		}
		tenant = scope.SandboxTenantID()
	}
	if store.For(tenant) == nil {
		return nil
	}
	destroy := action == destroyMachine
	var err error
	switch m := msg.(type) {
	case *pb.DestroySandboxRequest, *pb.CancelSessionRequest, *pb.CompleteSessionRequest,
		*pb.ExposePortRequest, *pb.UnexposePortRequest, *pb.CreateCronRequest, *pb.CreateWebhookRequest:
		session := msg.(interface{ GetSessionId() string }).GetSessionId()
		ids := []string{id}
		// Leave a foreign session to the handler's existing ownership
		// check, exactly as for an absent session.
		if inst, ok := s.sandboxMgr.GetInstance(session); ok && inst != nil {
			if (sandbox.TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
				ids = append(ids, inst.ID)
			} else if inst.Config.TenantID == tenant {
				return connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
			}
		}
		err = store.CheckSession(ctx, tenant, session, ids, destroy)
	case *pb.RestoreSandboxCheckpointRequest:
		err = store.CheckCheckpoint(ctx, tenant, m.GetCheckpointId(), false)
	case *pb.DeleteSandboxCheckpointRequest:
		err = store.CheckCheckpoint(ctx, tenant, m.GetCheckpointId(), true)
	case *pb.DeleteSSHKeyRequest:
		// Do not use resolveUserID's synthetic admin fallback as proof of ownership.
		var user string
		if contextkeys.HasVerifiedTenantPrincipal(ctx) {
			user = contextkeys.GetAuthenticatedUserID(ctx)
			if user == "" {
				user = contextkeys.ExtractUserID(ctx, contextkeys.GetAPIKeyHash(ctx))
				if user == "anonymous" {
					user = ""
				}
			}
		}
		err = store.CheckSSHKeyDelete(ctx, tenant, m.GetKeyId(), user)
	case *pb.UpdateCronRequest:
		err = store.CheckCron(ctx, tenant, m.GetId(), false)
	case *pb.DeleteCronRequest:
		err = store.CheckCron(ctx, tenant, m.GetId(), true)
	case *pb.DeleteWebhookRequest:
		err = store.CheckWebhook(ctx, tenant, m.GetId())
	case *pb.StartSandboxCodingTaskRequest:
		err = store.CheckCoding(ctx, tenant, m.GetProjectId(), "", m.GetRequestId())
	case *pb.ControlSandboxCodingTaskRequest:
		err = store.CheckCoding(ctx, tenant, m.GetProjectId(), m.GetTaskId(), "")
	case *pb.UpdateAgentRequest, *pb.DeleteAgentRequest, *pb.DeleteTrooperRequest:
		err = store.CheckAgent(ctx, tenant, msg.(interface{ GetId() string }).GetId(), true)
	case *pb.ProvisionAgentRequest, *pb.SleepAgentRequest, *pb.WakeAgentRequest:
		err = store.CheckAgent(ctx, tenant, msg.(interface{ GetAgentId() string }).GetAgentId(), false)
	case *pb.ProvisionTrooperRequest, *pb.SleepTrooperRequest, *pb.WakeTrooperRequest:
		err = store.CheckAgent(ctx, tenant, msg.(interface{ GetTrooperId() string }).GetTrooperId(), false)
	default:
		if id == "" {
			return nil
		} // existing handlers validate missing IDs
		err = s.checkSelectedMachine(ctx, tenant, id, sessionID, destroy)
	}
	return productionError(err)
}

// Cancelling an agent session verifies the agent session's owner. Its ID
// alone is not proof of ownership of the optional guest with the same key.
func (s *Server) cleanupSessionMachine(ctx context.Context, session, tenant string) error {
	if s.sandboxMgr == nil {
		return nil
	}
	store := s.productionProjects().For(tenant)
	if store == nil {
		if inst, ok := s.sandboxMgr.GetInstance(session); ok && s.productionOwnerMismatch(tenant, inst) {
			return nil
		}
		_ = s.sandboxMgr.Destroy(ctx, session)
		return nil
	}
	if inst, ok := s.sandboxMgr.GetInstance(session); ok && inst != nil {
		if (sandbox.TenantInstanceScope{TenantID: tenant}).MatchesInstance(inst) {
			_ = s.sandboxMgr.Destroy(ctx, session)
		}
		return nil
	}

	// Destroy only addresses the local session map. After a restart or on
	// another replica request the same transition by the durable machine ID.
	var id string
	var persistent bool
	if store.DB == nil {
		return productionError(errors.New("database unavailable"))
	}
	err := store.DB.QueryRowxContext(ctx, `SELECT id,COALESCE(persistent,false)
 FROM sandbox_instances WHERE session_id=$1 AND COALESCE(NULLIF(instance_id,''),tenant_id)=$2
   AND destroyed_at IS NULL AND desired_state<>'terminated'
 ORDER BY created_at DESC LIMIT 1`, session, tenant).Scan(&id, &persistent)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return productionError(err)
	}
	if err := store.CheckMachines(ctx, tenant, []string{id}, true); err != nil {
		return productionError(err)
	}
	if persistent {
		_, err = s.lifecycleService().Stop(ctx, id)
	} else {
		_, err = s.lifecycleService().Terminate(ctx, id)
	}
	return productionError(err)
}

type machineActionKey struct{}

// WithMachinePermission uses the server's route declaration, including
// write-capable GET upgrades and POST endpoints that delete files.
func WithMachinePermission(r *http.Request, path, permission string) *http.Request {
	var action machineAction
	switch permission {
	case "sandboxes.view", "sandboxes.read":
		return r
	case "sandboxes.write":
		action = changeMachine
		if path == "/v1/sandbox/instances/{sandbox_id}/recover" {
			action = recoverMachine
		}
	default:
		action = destroyMachine
	}
	return r.WithContext(context.WithValue(r.Context(), machineActionKey{}, action))
}

// During handover an ID can still refer to the previous machine. Preserve
// ordinary ID writes, but never let an ambiguous session redirect a write
// onto or away from a protected machine, even for an owner.
func (s *Server) checkSelectedMachine(ctx context.Context, tenant, id, session string, destroy bool) error {
	return s.checkSelectedMachineTx(ctx, nil, tenant, id, session, destroy)
}

func (s *Server) checkSelectedMachineTx(ctx context.Context, tx *sql.Tx, tenant, id, session string, destroy bool) error {
	store := s.productionProjects().For(tenant)
	if store == nil {
		return nil
	}
	if session != "" {
		if current, ok := s.sandboxMgr.GetInstance(session); ok && current != nil {
			if !(sandbox.TenantInstanceScope{TenantID: tenant}).MatchesInstance(current) {
				return projects.ErrNotFound
			}
			if current.ID != id {
				err := store.CheckMachinesTx(projects.DenyProductionWrite(ctx), tx, tenant, []string{id, current.ID}, destroy)
				if errors.Is(err, projects.ErrForbidden) {
					return projects.ErrNotFound
				}
				return err
			}
		}
	}
	return store.CheckMachinesTx(ctx, tx, tenant, []string{id}, destroy)
}

func (s *Server) checkHTTPMachine(r *http.Request, tenant, id, session string) error {
	action, _ := r.Context().Value(machineActionKey{}).(machineAction)
	if action == noMachineWrite || s.productionProjects().For(tenant) == nil {
		return nil
	}
	if action == recoverMachine {
		return s.productionProjects().CheckRecovery(productionHTTPContext(r), tenant, id)
	}
	return s.checkSelectedMachine(productionHTTPContext(r), tenant, id, session, action == destroyMachine)
}
