package registry

import (
	"context"
	"os"

	"connectrpc.com/connect"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/pkg/authz"
	"github.com/everstacklabs/everstack/pkg/authz/authzconnect"
	"github.com/jmoiron/sqlx"
)

// authzResourceTypes are the concrete resource type names registered in the
// authorization model in addition to org/workspace/instance. Extend as more
// resource types get per-resource grants.
func authzResourceTypes() []string {
	return []string{"dataset", "agent", "prompt", "alert", "trace_view"}
}

// AuthzRegistry maps Connect procedures to (permission, resource) rules for the
// central enforcement point. It starts empty: every procedure is unmapped, so
// with RequireRule=false the interceptor is a no-op until rules are added. Roll
// out per service by adding entries, e.g.:
//
//	"/everstack.datasets.v1.DatasetsService/DeleteDataset": {
//	    Permission: authz.PermResourceDelete,
//	    Object: func(msg any) (authz.Object, bool) {
//	        m, ok := msg.(*datasetsv1.DeleteDatasetRequest)
//	        if !ok || m.GetId() == "" { return authz.Object{}, false }
//	        return authz.Resource("dataset", m.GetId()), true
//	    },
//	},
//
// Keeping this as the single place rules live makes coverage auditable.
func AuthzRegistry() authzconnect.Registry {
	return authzconnect.Registry{}
}

type authzLogger struct{}

func (authzLogger) Warnf(format string, args ...any) { logger.Warnf(format, args...) }

// BuildAuthzInterceptor constructs the central ReBAC enforcement point from a DB
// handle and environment flags, or returns nil to leave authorization to the
// existing per-handler checks during rollout.
//
//	EVS_AUTHZ_ENABLED=true  -> build the interceptor (default: disabled/nil)
//	EVS_AUTHZ_ENFORCE=true  -> deny on failed checks (default: shadow/log-only)
//
// The engine is backed by the relation_tuples table; populate it with
// authz.BackfillFromCloudSchema before turning on enforcement.
func BuildAuthzInterceptor(db *sqlx.DB) connect.Interceptor {
	if v := os.Getenv("EVS_AUTHZ_ENABLED"); v != "true" && v != "1" {
		return nil
	}
	if db == nil {
		logger.Warn("authz: EVS_AUTHZ_ENABLED set but no DB available; enforcement point disabled")
		return nil
	}

	store := authz.NewPostgresStore(db, "relation_tuples")
	engine := authz.NewEngine(store, authz.EverstackSchema().WithResourceTypes(authzResourceTypes()...))

	mode := authzconnect.ModeShadow
	if v := os.Getenv("EVS_AUTHZ_ENFORCE"); v == "true" || v == "1" {
		mode = authzconnect.ModeEnforce
	}
	logger.WithFields("enforce", mode == authzconnect.ModeEnforce).
		Info("authz: central ReBAC enforcement point enabled")

	return authzconnect.NewInterceptor(engine, AuthzRegistry(), authzconnect.Options{
		UserID: func(ctx context.Context) string {
			if uid := contextkeys.GetUserID(ctx); uid != "" {
				return uid
			}
			return contextkeys.CloudUserIDFromContext(ctx)
		},
		Mode:        mode,
		RequireRule: false, // unmapped procedures pass through during rollout
		Log:         authzLogger{},
	})
}
