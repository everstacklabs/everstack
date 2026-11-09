package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/api/internalauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
)

func TestGatewayMetadataCarriesOnlySignedVerifiedSurfaces(t *testing.T) {
	for _, surfaces := range [][]string{nil, {}, {"mcp"}, {"inference", "mcp", "telemetry", "a2a"}} {
		req := httptest.NewRequest("POST", "/v1/chat/completions", nil)
		req.Header.Set(internalauth.GatewayIdentityHeader, "client-forgery")
		plain := gatewayRequestMetadata(req.Context(), req)
		if len(plain.Get(internalauth.GatewayIdentityHeader)) != 0 {
			t.Fatal("client header forwarded")
		}
		ctx := contextkeys.WithTenantID(req.Context(), "tenant")
		if len(gatewayRequestMetadata(ctx, req.WithContext(ctx)).Get(internalauth.GatewayIdentityHeader)) != 0 {
			t.Fatal("host selection signed")
		}
		ctx = contextkeys.WithAPIKeySurfaces(contextkeys.WithAuthenticatedAPIKeyID(ctx, "tenant", "digest", "key-id"), surfaces)
		md := gatewayRequestMetadata(ctx, req.WithContext(ctx))
		h := http.Header{}
		for name, values := range md {
			for _, value := range values {
				h.Add(name, value)
			}
		}
		identity, ok := internalauth.GatewayKeyIdentity(h)
		if !ok || identity.TenantID != "tenant" || identity.KeyID != "key-id" || (identity.Surfaces == nil) != (surfaces == nil) || len(identity.Surfaces) != len(surfaces) {
			t.Fatal("verified identity did not survive hop")
		}
		if internalauth.IsInternalHeader(h) {
			t.Fatal("identity granted process-wide internal bypass")
		}
		// Changing mcp to unrestricted NULL without the process secret must fail.
		parts := strings.Split(h.Get(internalauth.GatewayIdentityHeader), ".")
		identity.Surfaces = nil
		identity.TenantID = "victim"
		data, _ := json.Marshal(identity)
		parts[0] = base64.RawURLEncoding.EncodeToString(data)
		h.Set(internalauth.GatewayIdentityHeader, strings.Join(parts, "."))
		if _, ok := internalauth.GatewayKeyIdentity(h); ok {
			t.Fatal("tampered forwarding marker verified")
		}
	}
}
