package registry

import (
	"strings"

	"connectrpc.com/connect"
	grpcserver "github.com/everstacklabs/everstack/internal/api/grpc/server"
	"github.com/everstacklabs/everstack/internal/api/grpc/server/middleware"
	apilic "github.com/everstacklabs/everstack/internal/api/policy"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/jmoiron/sqlx"
)

type AuthPolicy struct {
	M2MServices []string
	JWTServices []string
}

type Registry struct {
	m2m    map[string]struct{}
	jwt    map[string]struct{}
	DBConn *database.Conn
	Writer database.Writer
	LP     *apilic.Policy
	Shared bool
}

func New(policy AuthPolicy) *Registry {
	toSet := func(services []string) map[string]struct{} {
		m := make(map[string]struct{}, len(services))
		for _, s := range services {
			// normalize to "/<fqdn>/" so it matches req.Spec().Procedure prefix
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

func (r *Registry) SetSharedMode(shared bool) {
	r.Shared = shared
}

func (r *Registry) BuildInterceptors(service grpcserver.ConnectServer) []connect.Interceptor {
	// Use DB-backed session interceptor for self-hosted (validates session cookies
	// directly against the sessions table), or standard policy-only interceptor
	var apiKeyInterceptor connect.Interceptor
	if r.DBConn != nil && r.DBConn.RW != nil {
		apiKeyInterceptor = middleware.NewAPIKeyInterceptorWithSessionDB(false, r.LP, r.DBConn.RW)
	} else {
		apiKeyInterceptor = middleware.NewAPIKeyInterceptorWithPolicy(false, r.LP)
	}
	db := dbFromConn(r.DBConn)
	base := []connect.Interceptor{
		apiKeyInterceptor,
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

	// Placeholder: add JWT/RBAC when available
	// if r.match(r.jwt, servicePrefix) {
	// 	jwtMatch := func(proc string) bool { return r.match(r.jwt, proc) }
	// 	base = append(base, middleware.JWTAuthInterceptor(jwtMatch))
	// }

	return base
}

func dbFromConn(conn *database.Conn) *sqlx.DB {
	if conn == nil {
		return nil
	}
	return conn.RW
}
