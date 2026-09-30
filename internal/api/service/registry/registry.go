package registry

import (
	"strings"

	"connectrpc.com/connect"
	grpcserver "github.com/everstacklabs/everstack/internal/api/grpc/server"
	"github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	apilic "github.com/everstacklabs/everstack/internal/api/policy"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/jmoiron/sqlx"
)

type AuthPolicy struct {
	M2MServices []string
	JWTServices []string
}

type Registry struct {
	m2m             map[string]struct{}
	jwt             map[string]struct{}
	DBConn          *database.Conn
	Writer          database.Writer
	LP              *apilic.Policy
	cliDeviceTokens *deviceauth.TokenManager
	cliAuthDB       *sqlx.DB

	// Managed reports whether this gateway serves other people's tenants. Its
	// only consumer is LocalTenantInterceptor, which must inject nothing on a
	// managed gateway: a single local tenant id is meaningless there, and any
	// request that reaches a handler without one would otherwise be attributed
	// to it. Named for what it gates rather than for SharedDB, because a
	// gateway can be managed without a pre-opened shared pool — see
	// isManagedGateway in cmd/serve.
	Managed bool

	// Authz is the central ReBAC enforcement point. It is nil unless authz is
	// enabled at startup, and runs after authentication has populated the
	// caller's user and tenant context.
	Authz connect.Interceptor
}

func New(policy AuthPolicy) *Registry {
	toSet := func(services []string) map[string]struct{} {
		m := make(map[string]struct{}, len(services))
		for _, s := range services {
			if s = strings.Trim(strings.TrimSpace(s), "/"); s == "" {
				continue
			}
			m["/"+s+"/"] = struct{}{}
		}
		return m
	}
	return &Registry{
		m2m: toSet(policy.M2MServices),
		jwt: toSet(policy.JWTServices),
		LP:  apilic.NewDefaultPolicy(),
	}
}

func (r *Registry) match(set map[string]struct{}, procOrPrefix string) bool {
	for svc := range set {
		if strings.HasPrefix(procOrPrefix, svc) {
			return true
		}
	}
	return false
}

// SetDatabase wires a database connection and writer into the registry for later use.
func (r *Registry) SetDatabase(conn *database.Conn, writer database.Writer) {
	r.DBConn = conn
	r.Writer = writer
}

// SetManagedMode records whether this gateway serves other people's tenants.
// See Registry.Managed.
func (r *Registry) SetManagedMode(managed bool) {
	r.Managed = managed
}

// SetCLIDeviceTokenManager enables signed human CLI sessions on the bounded
// management RPC surface enforced by APIKeyConnectInterceptor.
func (r *Registry) SetCLIDeviceTokenManager(manager *deviceauth.TokenManager) {
	r.cliDeviceTokens = manager
}

// SetCLIAuthorizationDB wires the platform database used to authorize human
// CLI sessions on managed gateways. In single-database deployments this can be
// the same pool as DBConn.RW.
func (r *Registry) SetCLIAuthorizationDB(db *sqlx.DB) {
	r.cliAuthDB = db
}

func (r *Registry) BuildInterceptors(service grpcserver.ConnectServer) []connect.Interceptor {
	// Use DB-backed session interceptor for self-hosted (validates session cookies
	// directly against the sessions table), or standard policy-only interceptor
	var apiKeyInterceptor *middleware.APIKeyConnectInterceptor
	if r.DBConn != nil && r.DBConn.RW != nil {
		apiKeyInterceptor = middleware.NewAPIKeyInterceptorWithSessionDB(false, r.LP, r.DBConn.RW)
	} else {
		apiKeyInterceptor = middleware.NewAPIKeyInterceptorWithPolicy(false, r.LP)
	}
	if r.cliDeviceTokens != nil {
		apiKeyInterceptor.SetCLIDeviceTokenManager(r.cliDeviceTokens)
	}
	if r.cliAuthDB != nil {
		apiKeyInterceptor.SetCLIAuthorizationDB(r.cliAuthDB)
	}
	db := dbFromConn(r.DBConn)
	base := []connect.Interceptor{
		apiKeyInterceptor,
		middleware.NewLocalTenantInterceptor(db, r.Managed),
	}

	base = append(base,
		middleware.CallDurationHandler(),
		middleware.ActivityInterceptor(),
		middleware.ValidationHandler(),
		middleware.LLMActivityInterceptor(),
	)

	servicePrefix := service.MethodPrefix()

	if r.match(r.m2m, servicePrefix) {
		m2mMatch := func(proc string) bool { return r.match(r.m2m, proc) }
		base = append(base, middleware.M2MAuthInterceptor(m2mMatch))
	}

	if r.Authz != nil {
		base = append(base, r.Authz)
	}

	return base
}

// SetAuthzInterceptor wires the central authorization interceptor. Passing nil
// leaves the existing per-handler authorization behavior unchanged.
func (r *Registry) SetAuthzInterceptor(i connect.Interceptor) {
	r.Authz = i
}

func dbFromConn(conn *database.Conn) *sqlx.DB {
	if conn == nil {
		return nil
	}
	return conn.RW
}
