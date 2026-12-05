package v1

import (
	"context"
	"testing"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/billingmeter"
	"github.com/everstacklabs/everstack/internal/enterprise"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	gw "github.com/everstacklabs/everstack/internal/lib/handlers/gateway"
	"github.com/everstacklabs/everstack/internal/providers/factory"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/require"
)

func TestSelfHostedYAMLProvidersReceiveLocalBudgetMeter(t *testing.T) {
	previous := factory.Default
	factory.Default = factory.NewRegistry()
	t.Cleanup(func() { factory.Default = previous })
	var captured *factory.AggregatedInput
	factory.Default.Register("fake", func(in factory.AggregatedInput) (gw.Provider, error) { captured = &in; return nil, nil })
	s := &Server{ctx: context.WithValue(context.Background(), contextkeys.PrimaryDB, &sqlx.DB{}), cfg: &validator.GatewayConfig{Models: []validator.ModelConfig{{Provider: "fake", Model: []string{"priced-model"}}}}}
	s.bootstrapFromConfig()
	require.NotNil(t, captured)
	require.IsType(t, &billingmeter.LocalKeyMeter{}, captured.BillingMeter)
	require.True(t, captured.BillingMeter.Active())
	require.Equal(t, billingmeter.ProvenanceBYOK, captured.BillingProvenance)
	require.False(t, captured.BillingConfig("").Metered(), "self-hosted usage must never debit the Cloud wallet")
	require.Nil(t, s.billingMeter)
	// DB bundle construction uses the same selection, reusing the local meter.
	sink, provenance := s.providerSpendConfig(nil)
	require.Same(t, captured.BillingMeter, sink)
	require.Equal(t, billingmeter.ProvenanceBYOK, provenance)
}

func TestLocalSpendNeverReplacesCloudMeter(t *testing.T) {
	ctx := context.WithValue(context.Background(), contextkeys.PrimaryDB, &sqlx.DB{})
	cloud := &Server{ctx: context.WithValue(ctx, contextkeys.SharedGatewayMode, true)}
	cloud.billingOnce.Do(func() { cloud.billingMeter = billingmeter.New(nil, nil) })
	sink, provenance := cloud.providerSpendConfig(nil)
	require.Same(t, cloud.billingMeter, sink)
	require.Equal(t, billingmeter.ProvenancePlatform, provenance)
	require.Nil(t, cloud.localKeyMeter)
	enterprise.SetManagedGateway(true)
	t.Cleanup(func() { enterprise.SetManagedGateway(false) })
	managed := &Server{ctx: ctx}
	sink, provenance = managed.providerSpendConfig(nil)
	require.Nil(t, sink)
	require.Empty(t, provenance)
	require.Nil(t, managed.localKeyMeter)
}
