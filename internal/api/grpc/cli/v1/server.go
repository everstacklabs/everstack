package v1

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
	"github.com/google/uuid"
	gwruntime "github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/api/common"
	"github.com/everstacklabs/everstack/internal/api/surfaceauth"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/hosting/projects"
	apikeylib "github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	apikeyq "github.com/everstacklabs/everstack/internal/query/handlers/api_key"
	"github.com/everstacklabs/everstack/internal/sandbox"
	clipb "github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/cli/v1/cliconnect"
	"github.com/everstacklabs/everstack/pkg/tenant"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// CLIServer implements the CLIService ConnectRPC interface.
type CLIServer struct {
	db           *sqlx.DB
	sandboxMgr   *sandbox.SandboxManager
	deviceTokens *deviceauth.TokenManager
	entryDB      *sqlx.DB // platform policy only; nil fails closed on managed gateways
	authDB       *sqlx.DB // platform DB owning organization_members; nil = no recheck
}

// NewCLIServer creates a new CLI service handler.
func NewCLIServer(db *sqlx.DB, deviceTokens ...*deviceauth.TokenManager) *CLIServer {
	server := &CLIServer{db: db}
	if len(deviceTokens) > 0 {
		server.deviceTokens = deviceTokens[0]
	}
	return server
}

// SetSandboxManager injects the sandbox manager after initialization.
func (s *CLIServer) SetSandboxManager(mgr *sandbox.SandboxManager) {
	s.sandboxMgr = mgr
}

// apiKeyContext holds the user/org resolved from an API key.
type apiKeyContext struct {
	Email, OrgSlug string // Display hints from a verified device token only.
	UserID         string
	OrgID          string
	// Decision is the entry decision for a device-token principal, made for
	// the member the token resolved to on the request's instance. The CLI
	// handlers authenticate inside the handler, so there is no later context
	// to attach it to: it travels on the principal instead. Zero for API-key
	// principals and when no platform database is configured (no check ran).
	Decision entryaccess.Decision
}

// The CLI can authenticate a second credential inside its handler. Check
// that principal's decision even when another principal reached the interceptor.
func (s *CLIServer) authorizeCLIRequest(ctx context.Context, header http.Header, procedure string) (*apiKeyContext, error) {
	principal, err := s.resolveAPIKeyContext(ctx, header)
	if err != nil {
		return nil, err
	}
	permission, ok := surfaceauth.AccessFor(procedure)
	if !ok {
		return nil, connect.NewError(connect.CodePermissionDenied, entryaccess.ErrPermissionDenied)
	}
	if principal.Decision.Mode != "" {
		err = principal.Decision.CheckPermission(procedure, permission)
	} else {
		err = entryaccess.CheckPermission(ctx, s.entryDB, procedure, permission)
	}
	if errors.Is(err, entryaccess.ErrPolicyUnavailable) {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	return principal, nil
}

// resolveAPIKeyContext extracts user_id and org_id from the API key used to authenticate.
// Falls back to context keys if available.
func (s *CLIServer) resolveAPIKeyContext(ctx context.Context, header http.Header) (*apiKeyContext, error) {
	// A verified bearer carries both identities explicitly: organization is
	// the account/membership boundary, while context TenantID may be the
	// hostname-selected instance. Decode the token first so Whoami never
	// reports an instance UUID as the organization ID.
	if auth := header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		token := strings.TrimPrefix(auth, "Bearer ")
		return s.resolveJWTContext(ctx, token)
	}

	// Check for API key (canonical x-evs-api-key, falling back to legacy
	// x-mf-api-key / x-everstack-api-key).
	apiKey := common.GetHeader(header.Get, common.EverstackApiKey, common.LegacyMFApiKey, common.LegacyEverstackApiKey)

	// A device-flow JWT stored as the api key carries the organization
	// explicitly. Decode it BEFORE consulting the middleware principal: on a
	// managed gateway that principal's TenantID is the hostname-selected
	// instance id, not the org (EVS-309 review).
	if strings.HasPrefix(apiKey, "eyJ") {
		return s.resolveJWTContext(ctx, apiKey)
	}

	if contextkeys.GetAPIKeySurfaces(ctx) != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid API key"))
	}
	// API-key authentication can use the principal installed by middleware.
	userID := contextkeys.GetUserID(ctx)
	orgID := contextkeys.GetTenantID(ctx)
	if userID != "" && orgID != "" {
		return &apiKeyContext{UserID: userID, OrgID: orgID}, nil
	}
	if apiKey == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("authentication required"))
	}

	keyHash, ok := apikeylib.HashFromContext(ctx, apiKey)
	if !ok {
		return nil, connect.NewError(connect.CodeInternal, errors.New("API key hashing not configured"))
	}

	var result apiKeyContext
	q := apikeyq.NewGetApiKeyByHashQuery(keyHash, "", "")
	q.SetCandidates(apikeylib.HashCandidatesFromContext(ctx, apiKey))
	var err error
	if len(q.Candidates) > 0 {
		var value interface{}
		value, err = apikeyq.NewApiKeyByHashQueryHandler(s.db).Handle(ctx, q)
		if err == nil {
			row, ok := value.(apikeyq.APIKeyReadModel)
			if !ok || row.Surfaces != nil {
				err = sql.ErrNoRows
			} else {
				if row.UserID != nil {
					result.UserID = *row.UserID
				}
				if row.OrgID != nil {
					result.OrgID = *row.OrgID
				}
				tenantID := result.OrgID
				if row.InstanceID != nil && *row.InstanceID != "" {
					tenantID = *row.InstanceID
				}
				if !contextkeys.HostScopeAdmitsTenant(ctx, tenantID) || tenantlive.Deleted(tenantID) ||
					tenantlive.Moderated(tenantID, row.ID, result.UserID) {
					err = sql.ErrNoRows
				}
			}
		}
	} else {
		err = s.db.QueryRowContext(ctx,
			`SELECT COALESCE(user_id, ''), COALESCE(org_id, '') FROM api_keys WHERE hash = $1 AND NOT revoked AND surfaces IS NULL AND `+apikeylib.NotExpiredSQL,
			keyHash,
		).Scan(&result.UserID, &result.OrgID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid API key"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to resolve API key: %w", err))
	}
	if tenantlive.Deleted(result.OrgID) || tenantlive.Moderated(result.OrgID, "", result.UserID) {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid API key"))
	}

	if result.OrgID == "" {
		_ = s.db.QueryRowContext(ctx,
			`SELECT organization_id FROM organization_members WHERE user_id = $1 LIMIT 1`,
			result.UserID,
		).Scan(&result.OrgID)
	}

	if result.OrgID == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no organization associated with this API key"))
	}

	return &result, nil
}

// ConnectServer interface methods

func (s *CLIServer) RegisterConnectServer(opts ...connect.HandlerOption) (string, http.Handler) {
	return cliconnect.NewCLIServiceHandler(s, opts...)
}

func (s *CLIServer) FileDescriptor() protoreflect.FileDescriptor {
	return clipb.File_everstack_cli_v1_cli_service_proto
}

func (s *CLIServer) AppName() string {
	return cliconnect.CLIServiceName
}

func (s *CLIServer) MethodPrefix() string {
	return cliconnect.CLIServiceName
}

// RegisterGateway mounts the CLIService REST routes (GET /v1/cli/whoami and
// the rest of its google.api.http options) on the JSON gateway mux, for
// API-key callers such as the SDKs. They forward to the Connect handler, so
// its API-key resolution runs unchanged. The gateway's HTTP middleware
// rejects bearer tokens on these routes, so device-flow callers stay on
// Connect.
func (s *CLIServer) RegisterGateway(ctx context.Context, mux *gwruntime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	return clipb.RegisterCLIServiceHandlerFromEndpoint(ctx, mux, endpoint, opts)
}

// resolveJWTContext verifies a CLI device-flow token and extracts its identity.
func (s *CLIServer) resolveJWTContext(ctx context.Context, tokenStr string) (*apiKeyContext, error) {
	if s.deviceTokens == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("device token validation is not configured"))
	}
	identity, err := s.deviceTokens.Verify(tokenStr)
	if err != nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid or expired device token"))
	}
	if identity.InstanceID != "" {
		currentInstanceID := contextkeys.GetTenantID(ctx)
		if currentInstanceID == "" || currentInstanceID != identity.InstanceID {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("CLI token is not valid for this instance"))
		}
	}
	// Mixed credentials: when the middleware already established the
	// request's organization (session cookie on an instance host, or an
	// API-key principal), the JWT must be for that same organization. A
	// token for another org would otherwise become the acting principal and
	// read that org's sandboxes (EVS-309 review).
	if requestOrg := requestOrganizationID(ctx); requestOrg != "" && requestOrg != identity.OrganizationID {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("CLI token is not valid for this organization"))
	}
	// A JWT is only proof of a past membership; when the platform DB is
	// available, require that the membership still exists.
	var decision entryaccess.Decision
	if s.authDB == nil && entryaccess.Managed(ctx) {
		return nil, connect.NewError(connect.CodeUnavailable, entryaccess.ErrPolicyUnavailable)
	}
	if s.authDB != nil {
		decision, err = s.currentMembershipDecision(ctx, identity)
		if err != nil {
			return nil, err
		}
	}
	return &apiKeyContext{UserID: identity.UserID, OrgID: identity.OrganizationID, Email: identity.Email, OrgSlug: identity.OrganizationSlug, Decision: decision}, nil
}

// requestOrganizationID returns the organization the middleware bound this
// request to, or "" when no principal was established before the handler.
func requestOrganizationID(ctx context.Context) string {
	// Shared gateway: the tenant middleware installs the tenant config and
	// the INSTANCE id as TenantID; the organization lives on the config.
	if tc := tenant.ConfigFromContext(ctx); tc != nil && tc.OrganizationID != "" {
		return tc.OrganizationID
	}
	// Direct managed gateway: the cookie middleware carries the host's
	// organization in the verified instance scope.
	if scope, ok := contextkeys.RequestInstanceScopeFromContext(ctx); ok {
		return scope.OrganizationID
	}
	// Self-hosted: TenantID is the organization id.
	if contextkeys.IsTenantAuthenticated(ctx) {
		return contextkeys.GetTenantID(ctx)
	}
	return ""
}

// SetAuthorizationDB wires the existing membership database that owns
// everstack.organization_members so device-JWT principals are checked for
// current membership on every call.
func (s *CLIServer) SetAuthorizationDB(db *sqlx.DB) {
	s.authDB = db
}

// SetEntryAuthorizationDB separates platform policy from credential checks.
func (s *CLIServer) SetEntryAuthorizationDB(db *sqlx.DB) { s.entryDB = db }

func (s *CLIServer) requireCurrentMembership(ctx context.Context, identity *deviceauth.Identity) error {
	_, err := s.currentMembershipDecision(ctx, identity)
	return err
}

// currentMembershipDecision is requireCurrentMembership with the entry
// decision for the member on the request's instance.
func (s *CLIServer) currentMembershipDecision(ctx context.Context, identity *deviceauth.Identity) (entryaccess.Decision, error) {
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var membership struct {
		Role   string `db:"role"`
		UserID string `db:"user_id"`
	}
	err := s.authDB.GetContext(queryCtx, &membership,
		`SELECT COALESCE(om.role, '') AS role, om.user_id::text AS user_id
		 FROM everstack.organization_members om
		 WHERE om.user_id::text = $1 AND om.organization_id::text = $2
		 LIMIT 1`, identity.UserID, identity.OrganizationID)
	if errors.Is(err, sql.ErrNoRows) && strings.TrimSpace(identity.Email) != "" {
		// Older device tokens carry the identity-service user id; resolve
		// through a verified identity link, as the API-key interceptor does.
		err = s.authDB.GetContext(queryCtx, &membership,
			`SELECT COALESCE(om.role, '') AS role, om.user_id::text AS user_id
			 FROM everstack.organization_members om
			 JOIN everstack.identity_links il ON il.user_id = om.user_id
			 WHERE il.email_verified = TRUE AND lower(il.email_at_link) = lower($2::text)
			   AND om.organization_id::text = $1
			 LIMIT 1`, identity.OrganizationID, strings.TrimSpace(identity.Email))
	}
	if err != nil || strings.TrimSpace(membership.UserID) == "" {
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			logger.WithError(err).Warn("cli: membership lookup failed")
		}
		return entryaccess.Decision{}, connect.NewError(connect.CodeUnauthenticated, errors.New("CLI token user is no longer a member of this organization"))
	}
	// Refused once the account's credentials were revoked after the token
	// was issued (an undone email change).
	revoked, err := deviceauth.CredentialsRevoked(queryCtx, s.authDB, membership.UserID, identity.IssuedAt)
	if err != nil {
		logger.WithError(err).Warn("cli: credential revocation check failed")
		return entryaccess.Decision{}, connect.NewError(connect.CodeUnauthenticated, errors.New("CLI token could not be checked"))
	}
	if revoked {
		return entryaccess.Decision{}, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid or expired device token"))
	}
	target := entryaccess.Target{}
	if tc := tenant.ConfigFromContext(ctx); tc != nil {
		target = entryaccess.Target{OrganizationID: tc.OrganizationID, OrganizationSlug: tc.OrgSlug, InstanceID: tc.InstanceID}
	} else if scope, ok := contextkeys.RequestInstanceScopeFromContext(ctx); ok {
		target = entryaccess.Target{OrganizationID: scope.OrganizationID, InstanceID: scope.InstanceID}
	} else {
		target.InstanceID = identity.InstanceID
	}
	decision := entryaccess.Decide(queryCtx, s.entryDB, membership.UserID, target, "cli_handler")
	if !decision.Allowed {
		if decision.Unavailable {
			// The policy could not be read: an outage, not a bad token.
			return entryaccess.Decision{}, connect.NewError(connect.CodeUnavailable, errors.New("access verification unavailable, retry shortly"))
		}
		return entryaccess.Decision{}, connect.NewError(connect.CodeUnauthenticated, errors.New("CLI token user is no longer a member of this organization"))
	}
	return decision, nil
}

// ============================================
// Whoami
// ============================================

func (s *CLIServer) Whoami(ctx context.Context, req *connect.Request[clipb.WhoamiRequest]) (*connect.Response[clipb.WhoamiResponse], error) {
	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServiceWhoamiProcedure)
	if err != nil {
		return nil, err
	}

	var email, orgSlug string
	_ = s.db.GetContext(ctx, &email, `SELECT email FROM users WHERE id = $1`, akCtx.UserID)
	_ = s.db.GetContext(ctx, &orgSlug, `SELECT slug FROM organizations WHERE id = $1`, akCtx.OrgID)

	// Managed identity records may be absent from the local gateway DB.
	if email == "" {
		email = akCtx.Email
	}
	if orgSlug == "" {
		orgSlug = akCtx.OrgSlug
	}
	return connect.NewResponse(&clipb.WhoamiResponse{
		UserId:  akCtx.UserID,
		Email:   email,
		OrgId:   akCtx.OrgID,
		OrgSlug: orgSlug,
	}), nil
}

// ============================================
// Config management
// ============================================

type worktreeConfigRow struct {
	ID          uuid.UUID `db:"id"`
	OrgID       uuid.UUID `db:"org_id"`
	UserID      uuid.UUID `db:"user_id"`
	ProjectName string    `db:"project_name"`
	ConfigYAML  string    `db:"config_yaml"`
	ConfigHash  string    `db:"config_hash"`
	Branch      *string   `db:"branch"`
	GitRemote   *string   `db:"git_remote"`
	PushedAt    string    `db:"pushed_at"`
	CreatedAt   string    `db:"created_at"`
}

func (s *CLIServer) PushConfig(ctx context.Context, req *connect.Request[clipb.PushConfigRequest]) (*connect.Response[clipb.PushConfigResponse], error) {
	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServicePushConfigProcedure)
	if err != nil {
		return nil, err
	}
	orgID := akCtx.OrgID
	userID := akCtx.UserID

	configYAML := req.Msg.ConfigYaml
	configHash := req.Msg.ConfigHash
	if configHash == "" {
		h := sha256.Sum256([]byte(configYAML))
		configHash = hex.EncodeToString(h[:])
	}

	// Dedup check
	var existingID string
	err = s.db.GetContext(ctx, &existingID, `
		SELECT id FROM worktree_configs WHERE org_id = $1 AND config_hash = $2
	`, orgID, configHash)
	if err == nil {
		return connect.NewResponse(&clipb.PushConfigResponse{
			ConfigId: existingID,
			Created:  false,
		}), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to check existing config: %w", err))
	}

	id := uuid.New()
	var branch, gitRemote *string
	if req.Msg.Branch != nil {
		b := *req.Msg.Branch
		branch = &b
	}
	if req.Msg.GitRemote != nil {
		g := *req.Msg.GitRemote
		gitRemote = &g
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO worktree_configs (id, org_id, user_id, project_name, config_yaml, config_hash, branch, git_remote)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, id, orgID, userID, req.Msg.ProjectName, configYAML, configHash, branch, gitRemote)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to insert config: %w", err))
	}

	logger.Infof("cli: pushed config %s for project %s (org: %s)", id, req.Msg.ProjectName, orgID)

	return connect.NewResponse(&clipb.PushConfigResponse{
		ConfigId: id.String(),
		Created:  true,
	}), nil
}

func (s *CLIServer) ListConfigs(ctx context.Context, req *connect.Request[clipb.ListConfigsRequest]) (*connect.Response[clipb.ListConfigsResponse], error) {
	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServiceListConfigsProcedure)
	if err != nil {
		return nil, err
	}
	orgID := akCtx.OrgID

	var rows []worktreeConfigRow

	if req.Msg.ProjectName != nil && *req.Msg.ProjectName != "" {
		err = s.db.SelectContext(ctx, &rows, `
			SELECT id, org_id, user_id, project_name, config_yaml, config_hash, branch, git_remote, pushed_at, created_at
			FROM worktree_configs WHERE org_id = $1 AND project_name = $2 ORDER BY pushed_at DESC
		`, orgID, *req.Msg.ProjectName)
	} else {
		err = s.db.SelectContext(ctx, &rows, `
			SELECT id, org_id, user_id, project_name, config_yaml, config_hash, branch, git_remote, pushed_at, created_at
			FROM worktree_configs WHERE org_id = $1 ORDER BY pushed_at DESC
		`, orgID)
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to list configs: %w", err))
	}

	configs := make([]*clipb.WorktreeConfig, len(rows))
	for i, r := range rows {
		configs[i] = rowToProto(&r)
	}

	return connect.NewResponse(&clipb.ListConfigsResponse{
		Configs: configs,
	}), nil
}

func (s *CLIServer) GetConfig(ctx context.Context, req *connect.Request[clipb.GetConfigRequest]) (*connect.Response[clipb.GetConfigResponse], error) {
	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServiceGetConfigProcedure)
	if err != nil {
		return nil, err
	}
	orgID := akCtx.OrgID

	var row worktreeConfigRow
	err = s.db.GetContext(ctx, &row, `
		SELECT id, org_id, user_id, project_name, config_yaml, config_hash, branch, git_remote, pushed_at, created_at
		FROM worktree_configs WHERE id = $1 AND org_id = $2
	`, req.Msg.ConfigId, orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("config not found"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to get config: %w", err))
	}

	return connect.NewResponse(&clipb.GetConfigResponse{
		Config: rowToProto(&row),
	}), nil
}

func (s *CLIServer) DeleteConfig(ctx context.Context, req *connect.Request[clipb.DeleteConfigRequest]) (*connect.Response[clipb.DeleteConfigResponse], error) {
	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServiceDeleteConfigProcedure)
	if err != nil {
		return nil, err
	}
	orgID := akCtx.OrgID

	result, err := s.db.ExecContext(ctx, `DELETE FROM worktree_configs WHERE id = $1 AND org_id = $2`, req.Msg.ConfigId, orgID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to delete config: %w", err))
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("config not found"))
	}

	return connect.NewResponse(&clipb.DeleteConfigResponse{Success: true}), nil
}

// ============================================
// Sandbox management
// ============================================

func (s *CLIServer) CreateSandbox(ctx context.Context, req *connect.Request[clipb.CreateSandboxRequest]) (*connect.Response[clipb.CreateSandboxResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("sandbox provisioning is not configured"))
	}

	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServiceCreateSandboxProcedure)
	if err != nil {
		return nil, err
	}

	// Load the pushed config from DB
	var row worktreeConfigRow
	err = s.db.GetContext(ctx, &row, `
		SELECT id, org_id, user_id, project_name, config_yaml, config_hash, branch, git_remote, pushed_at, created_at
		FROM worktree_configs WHERE id = $1 AND org_id = $2
	`, req.Msg.ConfigId, akCtx.OrgID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("config not found — run ewt push first"))
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to load config: %w", err))
	}

	// Build SandboxConfig from the pushed worktree config
	cfg := sandbox.DefaultSandboxConfig()
	cfg.Enabled = true
	cfg.Name = row.ProjectName
	cfg.SSHEnabled = true

	// Note: we don't set GitRepoURL because that requires a GitHub App installation ID.
	// Instead, the ewt.yaml config is passed as an env var for the sandbox to bootstrap from.

	// Inject ewt.yaml content as env var so the sandbox can bootstrap
	if cfg.EnvVars == nil {
		cfg.EnvVars = make(map[string]string)
	}
	cfg.EnvVars["EWT_CONFIG_YAML"] = row.ConfigYAML
	cfg.EnvVars["EWT_PROJECT_NAME"] = row.ProjectName

	// Create the sandbox
	sessionID := uuid.New().String()
	inst, err := s.sandboxMgr.GetOrCreate(ctx, sessionID, akCtx.OrgID, cfg)
	if err != nil {
		logger.WithError(err).Error("cli: failed to create sandbox")
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to create sandbox: %w", err))
	}

	logger.Infof("cli: created sandbox %s for project %s (org: %s)", inst.ID, row.ProjectName, akCtx.OrgID)

	return connect.NewResponse(&clipb.CreateSandboxResponse{
		SandboxId: inst.ID,
		Status:    string(inst.Status),
	}), nil
}

func (s *CLIServer) ListSandboxes(ctx context.Context, req *connect.Request[clipb.ListSandboxesRequest]) (*connect.Response[clipb.ListSandboxesResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("sandbox provisioning is not configured"))
	}

	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServiceListSandboxesProcedure)
	if err != nil {
		return nil, err
	}

	allInstances := s.sandboxMgr.ListInstances()
	sandboxes := make([]*clipb.SandboxSummary, 0)
	for _, inst := range allInstances {
		if inst.Config.TenantID == akCtx.OrgID {
			sandboxes = append(sandboxes, &clipb.SandboxSummary{
				Id:          inst.ID,
				ProjectName: inst.Name,
				Status:      string(inst.Status),
				CreatedAt:   timestamppb.New(inst.CreatedAt),
			})
		}
	}

	return connect.NewResponse(&clipb.ListSandboxesResponse{
		Sandboxes: sandboxes,
	}), nil
}

func (s *CLIServer) StopSandbox(ctx context.Context, req *connect.Request[clipb.StopSandboxRequest]) (*connect.Response[clipb.StopSandboxResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("sandbox provisioning is not configured"))
	}

	akCtx, err := s.authorizeCLIRequest(ctx, req.Header(), cliconnect.CLIServiceStopSandboxProcedure)
	if err != nil {
		return nil, err
	}

	// Verify the sandbox belongs to this tenant
	inst, ok := s.sandboxMgr.GetBySandboxID(req.Msg.SandboxId)
	if !ok || inst == nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}
	if inst.Config.TenantID != akCtx.OrgID {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("sandbox not found"))
	}

	if s.sandboxMgr.ProductionEnabled() {
		accessCtx := ctx
		// An explicit CLI credential is a second principal. A key or an
		// unverified device login cannot borrow an outer dashboard decision.
		if req.Header().Get("Authorization") != "" || common.GetHeader(req.Header().Get, common.EverstackApiKey, common.LegacyMFApiKey, common.LegacyEverstackApiKey) != "" {
			accessCtx = projects.WithLoginDecision(ctx, akCtx.Decision)
		}
		instance := inst.InstanceID
		if instance == "" {
			instance = inst.Config.TenantID
		}
		if err := s.sandboxMgr.CheckMachineWrite(accessCtx, instance, inst.ID, ""); err != nil {
			if errors.Is(err, sandbox.ErrProductionForbidden) {
				return nil, connect.NewError(connect.CodePermissionDenied, err)
			}
			return nil, connect.NewError(connect.CodeUnavailable, err)
		}
	}
	if err := s.sandboxMgr.StopSandbox(ctx, req.Msg.SandboxId); err != nil {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to stop sandbox: %w", err))
	}

	return connect.NewResponse(&clipb.StopSandboxResponse{Success: true}), nil
}

// ============================================
// Helpers
// ============================================

func rowToProto(r *worktreeConfigRow) *clipb.WorktreeConfig {
	cfg := &clipb.WorktreeConfig{
		Id:          r.ID.String(),
		ProjectName: r.ProjectName,
		ConfigHash:  r.ConfigHash,
		ConfigYaml:  r.ConfigYAML,
		Branch:      r.Branch,
		GitRemote:   r.GitRemote,
		PushedAt:    timestamppb.Now(), // TODO: parse r.PushedAt
	}
	return cfg
}
