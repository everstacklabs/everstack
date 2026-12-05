package transport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/auth/entryaccess"
	"github.com/everstacklabs/everstack/internal/auth/oauthserver"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/domain"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/service"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/lib/authratelimit"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/lib/requesthost"
	"github.com/everstacklabs/everstack/pkg/authz/authzhttp"
	"github.com/everstacklabs/everstack/pkg/ctxkeys"
	authv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/auth/v1/authconnect"
	"github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// SelfHostedAuthHandler implements the self-hosted auth endpoints
type SelfHostedAuthHandler struct {
	*AuthHandler
	selfHostedSvc   *service.SelfHostedAuthService
	cfg             *domain.InternalConfig
	seatLimit       int // From license, 0 = unlimited
	batchCheck      *authzhttp.Handler
	deviceAuth      deviceauth.Store
	organizations   *service.OrganizationService
	deviceTokens    *deviceauth.TokenManager
	externalAuthURL string
	oauthHandler    http.Handler
	entryDB         *sqlx.DB

	// limiter guards the endpoints that accept or mint credentials. The
	// gateway serves these routes on instance hosts, where nothing else
	// rate-limits them, so without it credential stuffing is unbounded.
	limiter *authratelimit.AuthRateLimiter
}

type DeviceAuthorizationDependencies struct {
	Store         deviceauth.Store
	Organizations *service.OrganizationService
	Tokens        *deviceauth.TokenManager
	ExternalURL   string
}

// NewSelfHostedAuthHandler creates a new self-hosted auth handler.
func NewSelfHostedAuthHandler(
	cfg *domain.InternalConfig,
	svc *service.SelfHostedAuthService,
	seatLimit int,
	batchCheck *authzhttp.Handler,
	deviceDeps ...DeviceAuthorizationDependencies,
) *SelfHostedAuthHandler {
	handler := &SelfHostedAuthHandler{
		AuthHandler:   &AuthHandler{svc: svc.AuthService, cfg: cfg},
		selfHostedSvc: svc,
		cfg:           cfg,
		seatLimit:     seatLimit,
		batchCheck:    batchCheck,
		// Matches the cloud auth service: enough headroom for a real user
		// retrying on a bad connection, low enough that guessing passwords
		// from one source is impractical.
		limiter: authratelimit.NewAuthRateLimiter(20, 10),
	}
	if len(deviceDeps) > 0 {
		handler.deviceAuth = deviceDeps[0].Store
		handler.organizations = deviceDeps[0].Organizations
		handler.deviceTokens = deviceDeps[0].Tokens
		handler.externalAuthURL = deviceDeps[0].ExternalURL
	}
	return handler
}

// ConfigureOAuth mounts the first-party CLI authorization server on the same
// instance origin as the dashboard session. The browser session proves the
// user identity; the selected organization is bound into the one-time code.
func (h *SelfHostedAuthHandler) ConfigureOAuth(store oauthserver.Store, tokens *deviceauth.TokenManager) {
	if h == nil || store == nil || tokens == nil {
		return
	}
	h.oauthHandler = oauthserver.NewHandler(oauthserver.Config{
		Store: store,
		ResolveIdentity: func(r *http.Request) (*oauthserver.Identity, error) {
			user, unavailable := h.resolveSessionUserEntry(r.Context(), r.Header)
			if user == nil {
				if unavailable {
					// Not "sign in again": that would loop while the
					// policy cannot be read. Any other error is answered
					// as a server error.
					return nil, errEntryUnavailable()
				}
				return nil, oauthserver.ErrUnauthenticated
			}
			requestInstance, hasRequestInstance := contextkeys.RequestInstanceScopeFromContext(r.Context())
			return oauthIdentityForRequest(user, requestInstance, hasRequestInstance)
		},
		ResolveInstance: func(r *http.Request) (string, error) {
			requestInstance, ok := contextkeys.RequestInstanceScopeFromContext(r.Context())
			if !ok {
				return "", nil
			}
			return requestInstance.InstanceID, nil
		},
		AuthorizeRefresh: func(ctx context.Context, identity oauthserver.Identity) error {
			userID, err := uuid.Parse(identity.UserID)
			if err != nil {
				return oauthserver.ErrAccessDenied
			}
			orgID, err := uuid.Parse(identity.OrganizationID)
			if err != nil {
				return oauthserver.ErrAccessDenied
			}
			user, err := h.selfHostedSvc.GetUserWithOrganizations(ctx, userID)
			if err != nil {
				return err
			}
			if user == nil {
				return oauthserver.ErrAccessDenied
			}
			for _, org := range user.Organizations {
				if org.ID == orgID {
					return nil
				}
			}
			return oauthserver.ErrAccessDenied
		},
		IssueAccessToken: oauthserver.NewDeviceTokenIssuer(tokens, oauthserver.AccessTokenTTL),
	})
}

func oauthIdentityForRequest(
	user *domain.UserWithOrganizations,
	requestInstance contextkeys.RequestInstanceScope,
	hasRequestInstance bool,
) (*oauthserver.Identity, error) {
	if user == nil || len(user.Organizations) == 0 {
		return nil, oauthserver.ErrAccessDenied
	}
	org := user.Organizations[0]
	instanceID := ""
	if hasRequestInstance {
		instanceID = requestInstance.InstanceID
		matched := false
		for _, candidate := range user.Organizations {
			if candidate.ID.String() == requestInstance.OrganizationID {
				org = candidate
				matched = true
				break
			}
		}
		if !matched {
			return nil, oauthserver.ErrAccessDenied
		}
	}
	return &oauthserver.Identity{
		UserID:           user.User.ID.String(),
		Email:            user.User.Email,
		OrganizationID:   org.ID.String(),
		OrganizationSlug: org.Slug,
		InstanceID:       instanceID,
	}, nil
}

// GetSession returns the current user session if authenticated (overrides base handler for self-hosted)
//
// Resolution order:
//  1. Local self-hosted session cookie → DB lookup (most direct, fully populated)
//  2. Cloud-relay context (cloudUserID + tenant org from tenant_middleware) → DB lookup,
//     fallback to context-only synthesis. The tenant middleware has already
//     validated the cookie against the cloud DB; if our local DB doesn't have
//     a corresponding row, we still know the user is authenticated and which
//     org they're in, so we synthesize a UserWithOrganizations rather than
//     telling the FE the session is dead.
//
// Without step 2's synthesis, cloud-relay users on tenant instances whose
// local services-bundle DB does not yet have the cloud user/org rows hit a
// cascade: GetUserWithOrganizations returns nil → GetSession returns
// Authenticated:false → AuthGuard would redirect, OR the SPA renders with an
// empty session.user and useOrganizationId returns "" → sandbox queries are
// disabled → the overview tile reads "Sandbox runtime is not available".
func (h *SelfHostedAuthHandler) GetSession(ctx context.Context, req *connect.Request[authv1.GetSessionRequest]) (*connect.Response[authv1.GetSessionResponse], error) {
	user, unavailable := h.resolveSessionUserEntry(ctx, req.Header())
	if user == nil {
		if unavailable {
			// "Not authenticated" would bounce the SPA to login on an outage.
			return nil, errEntryUnavailable()
		}
		return connect.NewResponse(&authv1.GetSessionResponse{
			Authenticated: false,
		}), nil
	}

	protoUser := userToProto(&user.User, user.Organizations)

	return connect.NewResponse(&authv1.GetSessionResponse{
		Authenticated: true,
		User:          protoUser,
	}), nil
}

// resolveSessionUser is shared by the dashboard and device approval. It
// accepts an instance-local session (including one minted by the OIDC auth
// overhaul) and retains the verified cloud-relay fallback during migration.
func (h *SelfHostedAuthHandler) resolveSessionUser(ctx context.Context, header http.Header) *domain.UserWithOrganizations {
	user, _ := h.resolveSessionUserEntry(ctx, header)
	return user
}

// errEntryUnavailable answers a caller whose access policy could not be read
// in time. It is an outage: the caller may well be allowed in. A new error
// each time: a connect.Error carries per-response metadata and must not be
// shared between requests.
func errEntryUnavailable() error {
	return connect.NewError(connect.CodeUnavailable, errors.New("access verification unavailable, retry shortly"))
}

// localSessionEntry rechecks a local session's cloud identity against the
// platform before a team-management RPC acts. The handler is the gate on
// these procedures, so the decision is used here and not attached: the
// request's own decision, when a middleware admitted it, is already on the
// context and is keyed by the id that middleware stamped, not by this
// external id.
func (h *SelfHostedAuthHandler) localSessionEntry(ctx context.Context, externalID string) error {
	decision := entryaccess.DecideCloudIdentity(ctx, h.entryDB, externalID, entryaccess.FromContext(ctx), "local_session")
	switch {
	case decision.Allowed:
		return nil
	case decision.Unavailable:
		return errEntryUnavailable()
	}
	return connect.NewError(connect.CodeUnauthenticated, errors.New("invalid session"))
}

// resolveSessionUserEntry is resolveSessionUser plus whether a nil user means
// "the access policy could not be read" rather than "not signed in". Callers
// that can say so answer Unavailable, so an outage does not read as a
// sign-out. The decision itself is not attached here, for the reason given on
// localSessionEntry.
func (h *SelfHostedAuthHandler) resolveSessionUserEntry(ctx context.Context, header http.Header) (*domain.UserWithOrganizations, bool) {
	// 1. Local cookie path
	token := h.getSessionToken(header)

	var user *domain.UserWithOrganizations

	if token != "" {
		var err error
		user, err = h.selfHostedSvc.GetSessionUser(ctx, token)
		if err != nil {
			logger.WithError(err).Info("auth: session check failed")
		}
	}

	localSession := user != nil

	// 1b. Explicit instance sign-out short-circuits every fallback below.
	//     The browser still holds the cloud's parent-domain cookie, so
	//     without this the cloud-relay paths re-authenticate the user on the
	//     very next request and sign-out reads as a no-op. Returning nil here
	//     makes the SPA's AuthGuard bounce to the cloud, which is where a
	//     signed-out user belongs; re-entering through the relay mints a
	//     fresh session and clears the marker.
	if user == nil && instanceSignedOut(header) {
		return nil, false
	}

	// 2. Cloud-relay path: tenant middleware already validated the cloud
	//    session and pushed the cloud user id plus the verified request instance
	//    into context. The instance scope carries its owning organization.
	cloudUID := ctxkeys.CloudUserIDFromContext(ctx)
	tenantOrgID := sessionOrganizationID(ctx)

	if user == nil && cloudUID != "" {
		uid, err := uuid.Parse(cloudUID)
		if err == nil {
			user, err = h.selfHostedSvc.GetUserWithOrganizations(ctx, uid)
			if err != nil {
				logger.WithError(err).Info("auth: cloud user lookup failed")
			}
		}
	}

	// 3. Synthesize from cloud-relay context when the local DB doesn't have
	//    the user. The middleware's validation is the source of truth here —
	//    the local DB is an out-of-sync replica from the FE's perspective.
	if user == nil && cloudUID != "" && tenantOrgID != "" {
		uid, err := uuid.Parse(cloudUID)
		if err == nil {
			orgUUID, parseErr := uuid.Parse(tenantOrgID)
			if parseErr == nil {
				user = &domain.UserWithOrganizations{
					User: domain.User{ID: uid},
					Organizations: []domain.OrganizationMembership{
						{ID: orgUUID, Role: "member"},
					},
				}
				logger.WithFields("cloud_user_id", cloudUID, "tenant_org_id", tenantOrgID).
					Info("auth: synthesized session from tenant context (local DB lookup miss)")
			}
		}
	}

	if user == nil {
		return nil, false
	}

	{
		target := entryaccess.FromContext(ctx)
		// Existing cloud middleware already verifies membership. Local sessions
		// are also rechecked by the shared decision against the platform DB.
		var decision entryaccess.Decision
		if localSession {
			decision = entryaccess.DecideCloudIdentity(ctx, h.entryDB, user.User.ExternalID, target, "local_session")
		} else {
			decision = entryaccess.Decide(ctx, h.entryDB, cloudUID, target, "local_session")
		}
		if !decision.Allowed {
			return nil, decision.Unavailable
		}
	}
	// 3b. Managed gateway: the platform is the only authority on membership.
	//     cookieSessionAuthMiddleware verified this user against the
	//     host-selected instance's organization in the platform DB and put
	//     that org (scope) and role in context. Gateway-local membership rows
	//     are not maintained per tenant (logins no longer upsert them), so
	//     they may be missing or name another tenant's org; the session is
	//     scoped to exactly the host org with the platform role.
	user = scopeManagedSessionToHostOrganization(ctx, user)

	// 4. In cloud-relay mode the tenant_org context seeds the membership the
	//    middleware verified. A purely self-hosted session whose user belongs
	//    to no organization (a removed member) is not signed in to anything:
	//    a session never grants a membership, so it resolves to no user.
	if len(user.Organizations) == 0 {
		orgUUID, err := uuid.Parse(tenantOrgID)
		if tenantOrgID == "" || err != nil {
			logger.Infof("auth: session user %s has no organization", user.User.ID)
			return nil, false
		}
		user.Organizations = []domain.OrganizationMembership{
			{ID: orgUUID, Role: "member"},
		}
	}

	return user, false
}

// scopeManagedSessionToHostOrganization replaces a session user's
// organizations with the single host-selected organization and the role the
// platform verified for it. It applies only on a managed gateway, and only
// when the request was authenticated for the host instance; otherwise user is
// returned unchanged.
func scopeManagedSessionToHostOrganization(ctx context.Context, user *domain.UserWithOrganizations) *domain.UserWithOrganizations {
	if user == nil || !enterprise.ManagedGateway() || !contextkeys.IsTenantAuthenticated(ctx) {
		return user
	}
	scope, ok := contextkeys.RequestInstanceScopeFromContext(ctx)
	if !ok {
		return user
	}
	orgID, err := uuid.Parse(scope.OrganizationID)
	if err != nil {
		return user
	}
	role := strings.TrimSpace(contextkeys.GetUserRole(ctx))
	if role == "" {
		role = "member"
	}
	membership := domain.OrganizationMembership{ID: orgID, Slug: scope.OrganizationSlug, Name: scope.OrganizationSlug, Role: role}
	for _, local := range user.Organizations {
		if local.ID == orgID && local.Name != "" {
			membership.Name = local.Name
			if membership.Slug == "" {
				membership.Slug = local.Slug
			}
		}
	}
	scoped := *user
	scoped.Organizations = []domain.OrganizationMembership{membership}
	return &scoped
}

func sessionOrganizationID(ctx context.Context) string {
	if requestInstance, ok := contextkeys.RequestInstanceScopeFromContext(ctx); ok {
		return requestInstance.OrganizationID
	}
	return ctxkeys.TenantIDFromContext(ctx)
}

// handleAuthzBatchCheck resolves the same authenticated identity used by the
// dashboard, installs its tenant and role in context, and delegates to the
// authorization engine.
func (h *SelfHostedAuthHandler) handleAuthzBatchCheck(w http.ResponseWriter, r *http.Request) {
	if h.batchCheck == nil {
		http.NotFound(w, r)
		return
	}

	ctx := r.Context()
	user, unavailable := h.resolveSessionUserEntry(ctx, r.Header)
	if user == nil {
		if unavailable {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "access verification unavailable, retry shortly", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return
	}

	tenant := contextkeys.GetTenantID(ctx)
	role := ""
	if len(user.Organizations) > 0 {
		if tenant == "" {
			tenant = user.Organizations[0].ID.String()
		}
		role = user.Organizations[0].Role
	}

	ctx = contextkeys.WithUserID(ctx, user.User.ID.String())
	if tenant != "" {
		ctx = contextkeys.WithTenantID(ctx, tenant)
	}
	if role != "" {
		ctx = contextkeys.WithUserRole(ctx, role)
	}
	h.batchCheck.BatchCheck(w, r.WithContext(ctx))
}

// GetAuthMode returns the authentication mode (cloud vs self-hosted)
func (h *SelfHostedAuthHandler) GetAuthMode(ctx context.Context, req *connect.Request[authv1.GetAuthModeRequest]) (*connect.Response[authv1.GetAuthModeResponse], error) {
	mode, hasUsers, err := h.selfHostedSvc.GetAuthMode(ctx)
	if err != nil {
		logger.WithError(err).Error("auth: failed to get auth mode")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var protoMode authv1.AuthMode
	switch mode {
	case service.AuthModeCloud:
		protoMode = authv1.AuthMode_AUTH_MODE_CLOUD
	case service.AuthModeSelfHosted:
		protoMode = authv1.AuthMode_AUTH_MODE_SELF_HOSTED
	default:
		protoMode = authv1.AuthMode_AUTH_MODE_UNSPECIFIED
	}

	return connect.NewResponse(&authv1.GetAuthModeResponse{
		Mode:     protoMode,
		HasUsers: hasUsers,
	}), nil
}

// Register creates the first admin user (becomes instance owner)
func (h *SelfHostedAuthHandler) Register(ctx context.Context, req *connect.Request[authv1.RegisterRequest]) (*connect.Response[authv1.RegisterResponse], error) {
	email := req.Msg.Email
	password := req.Msg.Password
	name := req.Msg.Name

	if email == "" || password == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("email and password are required"))
	}

	ipAddress := getClientIP(req.Header())
	userAgent := req.Header().Get("User-Agent")

	userWithOrgs, session, err := h.selfHostedSvc.Register(ctx, email, password, name, &ipAddress, &userAgent)
	if err != nil {
		if errors.Is(err, service.ErrInstanceHasOwner) {
			return nil, connect.NewError(connect.CodeAlreadyExists, err)
		}
		if errors.Is(err, service.ErrSelfHostedOnly) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		logger.WithError(err).Error("auth: registration failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	protoUser := userToProto(&userWithOrgs.User, userWithOrgs.Organizations)

	resp := connect.NewResponse(&authv1.RegisterResponse{
		Success: true,
		User:    protoUser,
		// SessionToken is left empty on purpose: the HttpOnly cookie below
		// carries the session, and a token in the body is readable by script.
	})

	// Set session cookie in response header
	cookie := h.buildSessionCookie(ctx, req.Header(), session)
	resp.Header().Add("Set-Cookie", cookie)

	return resp, nil
}

// Login authenticates with email and password
func (h *SelfHostedAuthHandler) Login(ctx context.Context, req *connect.Request[authv1.LoginRequest]) (*connect.Response[authv1.LoginResponse], error) {
	email := req.Msg.Email
	password := req.Msg.Password

	if email == "" || password == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("email and password are required"))
	}

	ipAddress := getClientIP(req.Header())
	userAgent := req.Header().Get("User-Agent")

	userWithOrgs, session, err := h.selfHostedSvc.Login(ctx, email, password, &ipAddress, &userAgent)
	if err != nil {
		if errors.Is(err, service.ErrInvalidCredentials) {
			return nil, connect.NewError(connect.CodeUnauthenticated, err)
		}
		if errors.Is(err, service.ErrNoOrganization) {
			return nil, connect.NewError(connect.CodePermissionDenied, err)
		}
		logger.WithError(err).Error("auth: login failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	protoUser := userToProto(&userWithOrgs.User, userWithOrgs.Organizations)

	resp := connect.NewResponse(&authv1.LoginResponse{
		Success: true,
		User:    protoUser,
		// SessionToken is left empty on purpose: the HttpOnly cookie below
		// carries the session, and a token in the body is readable by script.
	})

	// Set session cookie in response header
	cookie := h.buildSessionCookie(ctx, req.Header(), session)
	resp.Header().Add("Set-Cookie", cookie)

	return resp, nil
}

// RequestMagicLink sends a magic link email for passwordless login
func (h *SelfHostedAuthHandler) RequestMagicLink(ctx context.Context, req *connect.Request[authv1.RequestMagicLinkRequest]) (*connect.Response[authv1.RequestMagicLinkResponse], error) {
	email := req.Msg.Email
	if email == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("email is required"))
	}

	message, err := h.selfHostedSvc.RequestMagicLink(ctx, email)
	if err != nil {
		logger.WithError(err).Error("auth: magic link request failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&authv1.RequestMagicLinkResponse{
		Success: true,
		Message: message,
	}), nil
}

// VerifyMagicLink verifies a magic link token and creates a session
func (h *SelfHostedAuthHandler) VerifyMagicLink(ctx context.Context, req *connect.Request[authv1.VerifyMagicLinkRequest]) (*connect.Response[authv1.VerifyMagicLinkResponse], error) {
	token := req.Msg.Token
	if token == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("token is required"))
	}

	ipAddress := getClientIP(req.Header())
	userAgent := req.Header().Get("User-Agent")

	userWithOrgs, session, err := h.selfHostedSvc.VerifyMagicLink(ctx, token, &ipAddress, &userAgent)
	if err != nil {
		if errors.Is(err, service.ErrInvalidToken) {
			return nil, connect.NewError(connect.CodeUnauthenticated, err)
		}
		if errors.Is(err, service.ErrNoOrganization) {
			return nil, connect.NewError(connect.CodePermissionDenied, err)
		}
		logger.WithError(err).Error("auth: magic link verification failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	protoUser := userToProto(&userWithOrgs.User, userWithOrgs.Organizations)

	resp := connect.NewResponse(&authv1.VerifyMagicLinkResponse{
		Success: true,
		User:    protoUser,
		// SessionToken is left empty on purpose: the HttpOnly cookie below
		// carries the session, and a token in the body is readable by script.
	})

	// Without this the session existed only in the database and the browser
	// that followed the link stayed signed out.
	resp.Header().Add("Set-Cookie", h.buildSessionCookie(ctx, req.Header(), session))

	return resp, nil
}

// errPasswordResetNotImplementedSelfHosted documents the gap: self-hosted has
// no local-DB password-reset flow yet. Operators reset passwords via DB tooling
// until this is implemented.
//
// TODO(self-hosted): implement local-DB password reset (token table + email
// dispatch via Sender). See services/auth/internal/transport/connect/
// cloud_handler.go for the BYOE pattern to mirror.
var errPasswordResetNotImplementedSelfHosted = connect.NewError(
	connect.CodeUnimplemented,
	errors.New("password reset is not yet implemented in self-hosted mode; reset via DB admin tooling"),
)

// RequestPasswordReset is not implemented in self-hosted mode.
func (h *SelfHostedAuthHandler) RequestPasswordReset(ctx context.Context, req *connect.Request[authv1.RequestPasswordResetRequest]) (*connect.Response[authv1.RequestPasswordResetResponse], error) {
	return nil, errPasswordResetNotImplementedSelfHosted
}

// CompletePasswordReset is not implemented in self-hosted mode.
func (h *SelfHostedAuthHandler) CompletePasswordReset(ctx context.Context, req *connect.Request[authv1.CompletePasswordResetRequest]) (*connect.Response[authv1.CompletePasswordResetResponse], error) {
	return nil, errPasswordResetNotImplementedSelfHosted
}

// CompleteEmailVerification is intentionally not supported in self-hosted mode.
func (h *SelfHostedAuthHandler) CompleteEmailVerification(ctx context.Context, req *connect.Request[authv1.CompleteEmailVerificationRequest]) (*connect.Response[authv1.CompleteEmailVerificationResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, errors.New("email verification is not used in self-hosted mode"))
}

// InviteTeamMember sends an invitation to join the team
func (h *SelfHostedAuthHandler) InviteTeamMember(ctx context.Context, req *connect.Request[authv1.InviteTeamMemberRequest]) (*connect.Response[authv1.InviteTeamMemberResponse], error) {
	// Get current user from session
	token := h.getSessionToken(req.Header())
	if token == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}

	sessionUser, err := h.selfHostedSvc.GetSessionUser(ctx, token)
	if err != nil || sessionUser == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid session"))
	}
	if err := h.localSessionEntry(ctx, sessionUser.User.ExternalID); err != nil {
		return nil, err
	}

	email := req.Msg.Email
	role := mapProtoToRole(req.Msg.Role)

	if email == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("email is required"))
	}

	// The active organization header only chooses among the caller's own
	// memberships; the service refuses anything else.
	activeOrgID := req.Header().Get("x-org-id")
	result, err := h.selfHostedSvc.InviteTeamMember(ctx, sessionUser, activeOrgID, email, role, h.seatLimit)
	if err != nil {
		if errors.Is(err, service.ErrRoleNotGrantable) {
			return nil, connect.NewError(connect.CodePermissionDenied, err)
		}
		if errors.Is(err, service.ErrOrganizationRequired) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if errors.Is(err, service.ErrUserAlreadyExists) {
			return nil, connect.NewError(connect.CodeAlreadyExists, err)
		}
		if errors.Is(err, service.ErrEmailAlreadyInvited) {
			return nil, connect.NewError(connect.CodeAlreadyExists, err)
		}
		logger.WithError(err).Error("auth: invite failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	resp := &authv1.InviteTeamMemberResponse{
		Success: result.Invitation != nil,
	}

	if result.UpgradeMessage != "" {
		resp.UpgradeMessage = &result.UpgradeMessage
	}

	if result.Invitation != nil {
		resp.Invitation = &authv1.Invitation{
			Id:        result.Invitation.ID.String(),
			Email:     result.Invitation.Email,
			Role:      mapRoleToProto(result.Invitation.Role),
			ExpiresAt: timestamppb.New(result.Invitation.ExpiresAt),
			CreatedAt: timestamppb.New(result.Invitation.CreatedAt),
			Accepted:  false,
		}
	}

	return connect.NewResponse(resp), nil
}

// AcceptInvitation accepts a team invitation and sets up the user account
func (h *SelfHostedAuthHandler) AcceptInvitation(ctx context.Context, req *connect.Request[authv1.AcceptInvitationRequest]) (*connect.Response[authv1.AcceptInvitationResponse], error) {
	token := req.Msg.Token
	password := req.Msg.Password
	name := req.Msg.Name

	if token == "" || password == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("token and password are required"))
	}

	ipAddress := getClientIP(req.Header())
	userAgent := req.Header().Get("User-Agent")

	userWithOrgs, _, err := h.selfHostedSvc.AcceptInvitation(ctx, token, password, name, &ipAddress, &userAgent)
	if err != nil {
		if errors.Is(err, service.ErrInvitationNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		if errors.Is(err, service.ErrInvitationExpired) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if errors.Is(err, service.ErrInvitationUsed) {
			return nil, connect.NewError(connect.CodeAlreadyExists, err)
		}
		if errors.Is(err, service.ErrInvitationRevoked) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		// An existing account invited back must use its current password.
		if errors.Is(err, service.ErrInvalidCredentials) {
			return nil, connect.NewError(connect.CodeUnauthenticated, err)
		}
		logger.WithError(err).Error("auth: accept invitation failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	protoUser := userToProto(&userWithOrgs.User, userWithOrgs.Organizations)

	return connect.NewResponse(&authv1.AcceptInvitationResponse{
		Success: true,
		User:    protoUser,
		// SessionToken is left empty on purpose: no caller reads it, and a
		// session token in a response body is readable by page script.
	}), nil
}

// ListTeamMembers returns all team members and pending invitations
func (h *SelfHostedAuthHandler) ListTeamMembers(ctx context.Context, req *connect.Request[authv1.ListTeamMembersRequest]) (*connect.Response[authv1.ListTeamMembersResponse], error) {
	// Get current user from session
	token := h.getSessionToken(req.Header())
	if token == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}

	sessionUser, err := h.selfHostedSvc.GetSessionUser(ctx, token)
	if err != nil || sessionUser == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid session"))
	}
	if err := h.localSessionEntry(ctx, sessionUser.User.ExternalID); err != nil {
		return nil, err
	}

	// Scope to the caller's own organizations; never list the whole table.
	orgIDs := make([]uuid.UUID, 0, len(sessionUser.Organizations))
	for _, org := range sessionUser.Organizations {
		orgIDs = append(orgIDs, org.ID)
	}
	members, pending, err := h.selfHostedSvc.ListTeamMembers(ctx, orgIDs)
	if err != nil {
		logger.WithError(err).Error("auth: list team members failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	protoMembers := make([]*authv1.TeamMember, 0, len(members))
	for _, m := range members {
		protoMembers = append(protoMembers, &authv1.TeamMember{
			User:     userToProto(m.User, nil).User,
			Role:     mapRoleToProto(m.Role),
			JoinedAt: timestamppb.New(m.JoinedAt),
		})
	}

	protoInvitations := make([]*authv1.Invitation, 0, len(pending))
	for _, inv := range pending {
		invitedByEmail := ""
		if inv.InvitedByEmail != nil {
			invitedByEmail = *inv.InvitedByEmail
		}
		protoInvitations = append(protoInvitations, &authv1.Invitation{
			Id:             inv.ID.String(),
			Email:          inv.Email,
			Role:           mapRoleToProto(inv.Role),
			InvitedByEmail: invitedByEmail,
			ExpiresAt:      timestamppb.New(inv.ExpiresAt),
			CreatedAt:      timestamppb.New(inv.CreatedAt),
			Accepted:       inv.AcceptedAt != nil,
		})
	}

	return connect.NewResponse(&authv1.ListTeamMembersResponse{
		Members:            protoMembers,
		PendingInvitations: protoInvitations,
		SeatLimit:          int32(h.seatLimit),
		SeatsUsed:          int32(len(members)),
	}), nil
}

// RemoveTeamMember removes a user from the team
func (h *SelfHostedAuthHandler) RemoveTeamMember(ctx context.Context, req *connect.Request[authv1.RemoveTeamMemberRequest]) (*connect.Response[authv1.RemoveTeamMemberResponse], error) {
	// Get current user from session
	token := h.getSessionToken(req.Header())
	if token == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}

	sessionUser, err := h.selfHostedSvc.GetSessionUser(ctx, token)
	if err != nil || sessionUser == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid session"))
	}
	if err := h.localSessionEntry(ctx, sessionUser.User.ExternalID); err != nil {
		return nil, err
	}

	userIDStr := req.Msg.UserId
	if userIDStr == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("user_id is required"))
	}

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid user_id"))
	}

	err = h.selfHostedSvc.RemoveTeamMember(ctx, sessionUser.User.ID, userID, managedOrganizationIDs(sessionUser))
	if err != nil {
		if errors.Is(err, service.ErrMemberNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		if errors.Is(err, service.ErrCannotRemoveOwner) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		if errors.Is(err, service.ErrCannotRemoveSelf) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, err)
		}
		logger.WithError(err).Error("auth: remove team member failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&authv1.RemoveTeamMemberResponse{
		Success: true,
	}), nil
}

// RevokeInvitation revokes a pending invitation
func (h *SelfHostedAuthHandler) RevokeInvitation(ctx context.Context, req *connect.Request[authv1.RevokeInvitationRequest]) (*connect.Response[authv1.RevokeInvitationResponse], error) {
	// Get current user from session
	token := h.getSessionToken(req.Header())
	if token == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("not authenticated"))
	}

	sessionUser, err := h.selfHostedSvc.GetSessionUser(ctx, token)
	if err != nil || sessionUser == nil {
		return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid session"))
	}
	if err := h.localSessionEntry(ctx, sessionUser.User.ExternalID); err != nil {
		return nil, err
	}

	invitationIDStr := req.Msg.InvitationId
	if invitationIDStr == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invitation_id is required"))
	}

	invitationID, err := uuid.Parse(invitationIDStr)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid invitation_id"))
	}

	err = h.selfHostedSvc.RevokeInvitation(ctx, invitationID, managedOrganizationIDs(sessionUser))
	if err != nil {
		if errors.Is(err, service.ErrInvitationNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		logger.WithError(err).Error("auth: revoke invitation failed")
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&authv1.RevokeInvitationResponse{
		Success: true,
	}), nil
}

// NewSelfHostedConnectHandler creates an http.Handler for the self-hosted auth service
func NewSelfHostedConnectHandler(cfg *domain.InternalConfig, svc *service.SelfHostedAuthService, seatLimit int) (string, http.Handler) {
	h := NewSelfHostedAuthHandler(cfg, svc, seatLimit, nil)
	path, handler := authconnect.NewAuthServiceHandler(h)
	// See Server.RegisterConnectServer: the cookie helpers need the Host.
	return path, requesthost.Middleware(handler)
}

// Limiter exposes the handler's rate limiter so the Connect surface can share
// the same buckets. Two limiters would mean two independent budgets, and a
// caller could simply spend both.
func (h *SelfHostedAuthHandler) Limiter() *authratelimit.AuthRateLimiter {
	return h.limiter
}

// limited wraps a handler in the per-caller rate limiter. Applied only to
// routes that accept or mint a credential; the read-heavy session routes are
// left alone so limiting them cannot slow the dashboard down.
func (h *SelfHostedAuthHandler) limited(next http.HandlerFunc) http.Handler {
	if h.limiter == nil {
		return next
	}
	return h.limiter.Wrap(next)
}

// RegisterHTTPRoutes registers the HTTP endpoints for login/register on the given router
// This is used to integrate with the main gateway router
func (h *SelfHostedAuthHandler) RegisterHTTPRoutes(router *mux.Router) {
	if h.oauthHandler != nil {
		router.Handle("/oauth/authorize", h.oauthHandler).Methods(http.MethodGet)
		router.Handle("/oauth/token", h.limiter.Wrap(h.oauthHandler)).Methods(http.MethodPost)
		router.Handle("/oauth/revoke", h.limiter.Wrap(h.oauthHandler)).Methods(http.MethodPost)
		router.Handle("/.well-known/oauth-authorization-server", h.oauthHandler).Methods(http.MethodGet)
	}
	router.HandleFunc("/api/auth/signin", h.handleCloudSignIn).Methods("GET")
	router.Handle("/api/auth/exchange", h.limited(h.handleTokenExchange)).Methods("GET")
	// Cloud relay → tenant landing. Cloud mints a single-use launch code
	// and 302s here; we exchange the code back-channel for the user identity
	// and mint our own builtin session. Replaces the older legacy
	// "?token=<long-lived JWT>" flow which leaked a real token in the URL.
	router.HandleFunc("/auth/cloud-callback", h.handleCloudCallback).Methods("GET")

	// Instance-side sign-out. The counterpart of cloud-callback above: that
	// route mints this instance's session, so this is the only process that
	// can end it. (internal/controlplane has a same-named endpoint for the
	// cloud-cookie-as-source-of-truth model, but instance hosts route to the
	// gateway, not the control plane, so it never sees these requests.)
	router.HandleFunc("/auth/instance-signout", h.handleInstanceSignout).Methods("POST")

	// OIDC relying-party routes (standard authorization_code + PKCE against the
	// cloud OpenID Provider). Flag-gated; dual-run with the launch-code flow.
	h.registerOIDCRelyingParty(router)

	// Frontend PDP: batch permission checks for per-resource UI gating.
	if h.batchCheck != nil {
		router.HandleFunc("/api/authz/batch-check", h.handleAuthzBatchCheck).Methods("POST")
		logger.Info("authz: BatchCheck endpoint mounted (/api/authz/batch-check)")
	}

	// HTTP Login endpoint - properly sets session cookie (ConnectRPC can't set cookies)
	router.Handle("/auth/login", h.limited(func(w http.ResponseWriter, r *http.Request) {
		logger.Info("auth: HTTP /auth/login endpoint called")

		// Parse JSON body
		var req struct {
			Email    string `json:"email"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid request body"})
			return
		}

		if req.Email == "" || req.Password == "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "email and password are required"})
			return
		}

		ctx := r.Context()
		ipAddress := r.Header.Get("X-Forwarded-For")
		if ipAddress == "" {
			ipAddress = r.RemoteAddr
		}
		userAgent := r.UserAgent()

		userWithOrgs, session, err := h.selfHostedSvc.Login(ctx, req.Email, req.Password, &ipAddress, &userAgent)
		if err != nil {
			logger.WithError(err).Info("auth: login failed")
			w.Header().Set("Content-Type", "application/json")
			if errors.Is(err, service.ErrInvalidCredentials) {
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid credentials"})
			} else if errors.Is(err, service.ErrNoOrganization) {
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]string{"error": noOrganizationMessage})
			} else {
				w.WriteHeader(http.StatusInternalServerError)
				json.NewEncoder(w).Encode(map[string]string{"error": "login failed"})
			}
			return
		}

		// Set session cookie using the session returned from the service
		h.selfHostedSvc.SetSessionCookieForRequest(w, r, session)

		// Never log session.Token: it is a bearer credential, and anyone with log
		// access could replay it to impersonate the user.
		logger.Infof("auth: HTTP /auth/login - user %s logged in", userWithOrgs.User.Email)

		// Return success response with user info
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"user": map[string]interface{}{
				"id":    userWithOrgs.User.ID.String(),
				"email": userWithOrgs.User.Email,
				"name":  userWithOrgs.User.Name,
			},
		})
	})).Methods("POST")

	// HTTP Register endpoint - properly sets session cookie (ConnectRPC can't set cookies)
	router.Handle("/auth/register", h.limited(func(w http.ResponseWriter, r *http.Request) {
		// Parse JSON body
		var req struct {
			Email    string  `json:"email"`
			Password string  `json:"password"`
			Name     *string `json:"name,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid request body"})
			return
		}

		if req.Email == "" || req.Password == "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{"error": "email and password are required"})
			return
		}

		ctx := r.Context()
		ipAddress := r.Header.Get("X-Forwarded-For")
		if ipAddress == "" {
			ipAddress = r.RemoteAddr
		}
		userAgent := r.UserAgent()

		userWithOrgs, session, err := h.selfHostedSvc.Register(ctx, req.Email, req.Password, req.Name, &ipAddress, &userAgent)
		if err != nil {
			logger.WithError(err).Info("auth: registration failed")
			w.Header().Set("Content-Type", "application/json")
			if errors.Is(err, service.ErrInstanceHasOwner) {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(map[string]string{"error": "instance already has an owner"})
			} else if errors.Is(err, service.ErrSelfHostedOnly) {
				w.WriteHeader(http.StatusForbidden)
				json.NewEncoder(w).Encode(map[string]string{"error": "registration is not available on this instance"})
			} else if errors.Is(err, service.ErrUserAlreadyExists) {
				w.WriteHeader(http.StatusConflict)
				json.NewEncoder(w).Encode(map[string]string{"error": "user already exists"})
			} else {
				w.WriteHeader(http.StatusInternalServerError)
				json.NewEncoder(w).Encode(map[string]string{"error": "registration failed"})
			}
			return
		}

		// Set session cookie using the session returned from the service
		h.selfHostedSvc.SetSessionCookieForRequest(w, r, session)

		logger.Infof("auth: user %s registered via HTTP endpoint", userWithOrgs.User.Email)

		// Return success response with user info
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"user": map[string]interface{}{
				"id":    userWithOrgs.User.ID.String(),
				"email": userWithOrgs.User.Email,
				"name":  userWithOrgs.User.Name,
			},
		})
	})).Methods("POST")
}

// Ensure SelfHostedAuthHandler implements authconnect.AuthServiceHandler at compile time.
var _ authconnect.AuthServiceHandler = (*SelfHostedAuthHandler)(nil)

// managedOrganizationIDs returns the organizations in which the session user
// may manage members (owner or admin). Member-management calls act only
// inside these.
func managedOrganizationIDs(user *domain.UserWithOrganizations) []uuid.UUID {
	if user == nil {
		return nil
	}
	ids := make([]uuid.UUID, 0, len(user.Organizations))
	for _, org := range user.Organizations {
		if domain.CanManageMembers(org.Role) {
			ids = append(ids, org.ID)
		}
	}
	return ids
}

// noOrganizationMessage is what the login form shows someone whose password
// is right but who belongs to no organization on this instance.
const noOrganizationMessage = "You're not a member of any organization on this instance. Ask an admin to invite you."
