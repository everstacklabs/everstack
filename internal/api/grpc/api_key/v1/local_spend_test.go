package v1

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	pb "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestManagedBudgetModeRequiresAnActiveCloudMeter(t *testing.T) {
	old := billingmeter.SpendLimitEnforced()
	defer billingmeter.SetSpendLimitEnforcement(old)
	s := &Server{ctx: t.Context()}
	require.Nil(t, s.organizationBudgetMode())
	s.ctx = context.WithValue(s.ctx, contextkeys.SharedGatewayMode, true)
	require.Nil(t, s.organizationBudgetMode())
	s.ctx = context.WithValue(s.ctx, contextkeys.BillingDB, &sqlx.DB{})
	for _, mode := range []bool{false, true} {
		billingmeter.SetSpendLimitEnforcement(mode)
		require.Equal(t, proto.Bool(mode), s.organizationBudgetMode())
	}
}

func TestLocalSpendMutationScopeAndReadFailure(t *testing.T) {
	db, err := sqlx.Open("pgx", "postgres://unused")
	require.NoError(t, err)
	require.NoError(t, db.Close()) // Proves no connection is needed for mode selection.
	ctx := context.WithValue(context.Background(), contextkeys.PrimaryDB, db)
	s := &Server{ctx: ctx}
	limits := &pb.ApiKeyLocalSpendLimits{DailyMicros: proto.Int64(1000000)}
	_, err = s.localLimitsForUpdate(limits)
	require.NoError(t, err)
	_, err = s.localLimitsForUpdate(&pb.ApiKeyLocalSpendLimits{})
	require.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
	keys := []*pb.ApiKey{{Id: "key-a", Name: "visible metadata"}}
	s.attachLocalSpend(contextkeys.WithTenantID(ctx, "tenant-a"), keys)
	require.NotNil(t, keys[0].LocalSpend)
	require.False(t, keys[0].LocalSpend.Available)
	require.Nil(t, keys[0].LocalSpend.Month)
	require.Equal(t, "visible metadata", keys[0].Name)
	// Scoped credentials cannot raise their own cap even with api_keys.read.
	ctx = contextkeys.WithAPIKeySurfaces(ctx, []string{apikey.RestrictedPolicy, "api:api_keys.read"})
	_, err = s.UpdateApiKey(ctx, connect.NewRequest(&pb.UpdateApiKeyRequest{Id: "key-a", LocalSpendLimits: limits}))
	require.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
	shared := &Server{ctx: context.WithValue(s.ctx, contextkeys.SharedGatewayMode, true)}
	_, err = shared.localLimitsForUpdate(limits)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	enterprise.SetManagedGateway(true)
	t.Cleanup(func() { enterprise.SetManagedGateway(false) })
	_, err = s.localLimitsForUpdate(limits)
	require.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	managed := []*pb.ApiKey{{Id: "key-a"}}
	s.attachLocalSpend(context.Background(), managed)
	require.Nil(t, managed[0].LocalSpend)
}
