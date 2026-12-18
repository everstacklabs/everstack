package middleware

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
	"github.com/everstacklabs/everstack/internal/database"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/lib/correlation"
	"github.com/everstacklabs/everstack/internal/lib/tenantlive"
	"github.com/everstacklabs/everstack/internal/telemetry"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1/gatewayconnect"
)

func TestEvaluationGatewayScope(t *testing.T) {
	const chat = gatewayconnect.GatewayServiceChatCompletionProcedure
	const list = gatewayconnect.GatewayServiceListModelsProcedure
	const other = "/everstack.datasets.v1.DatasetService/ListDatasets"
	tenantlive.SetDeletedCheck(func(id string) bool { return id == "deleted" })
	tenantlive.SetModerationCheck(func(id, _, _ string) bool { return id == "suspended" })
	t.Cleanup(func() { tenantlive.SetDeletedCheck(nil); tenantlive.SetModerationCheck(nil) })
	for _, tc := range []struct {
		tenant, allowed, proc, host string
		ok                          bool
	}{
		{"tenant", chat, chat, "", true},
		{"tenant", list, list, "tenant", true},
		{"tenant", chat, list, "", false},
		{"tenant", list, chat, "", false},
		{"tenant", other, other, "", false},
		{"tenant", chat, chat, "different", false},
		{"deleted", chat, chat, "", false},
		{"suspended", list, list, "", false},
	} {
		h := http.Header{}
		internalauth.SetGatewayTransportHeader(h)
		h.Set(internalauth.GatewayIdentityHeader, internalauth.SignGatewayIdentity(internalauth.GatewayIdentity{TenantID: tc.tenant, EvaluationProcedure: tc.allowed, CorrelationID: "edge-id", SessionID: "dataset-session"}))
		ctx := context.Background()
		if tc.host != "" {
			ctx = contextkeys.WithRequestInstanceScope(ctx, contextkeys.RequestInstanceScope{InstanceID: tc.host, OrganizationID: "org"})
		}
		got, err := (&APIKeyConnectInterceptor{}).validateAPIKey(ctx, h, tc.proc, "cid")
		if !tc.ok {
			if connect.CodeOf(err) != connect.CodeUnauthenticated || contextkeys.IsTenantAuthenticated(got) {
				t.Errorf("%+v: expected rejection, got %v", tc, err)
			}
			continue
		}
		if correlation.GetCorrelationID(got) != "edge-id" || contextkeys.ExtractSessionID(got) != "dataset-session" || telemetry.GetTraceContext(got).SessionID != "dataset-session" {
			t.Fatal("lost gateway correlation or session")
		}
		if err != nil || !contextkeys.IsTenantAuthenticated(got) || contextkeys.GetTenantID(got) != tc.tenant || database.TenantSchemaFromContext(got) != tc.tenant || contextkeys.GetAPIKeyID(got) != "" || contextkeys.GetAPIKeyHash(got) != "" {
			t.Errorf("%+v: tenant admission failed: %v", tc, err)
		}
	}
}
