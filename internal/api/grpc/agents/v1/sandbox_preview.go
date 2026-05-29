package v1

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"connectrpc.com/connect"

	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/sandbox/previewtoken"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
)

// SetPreviewSigner configures the HMAC signer used to generate signed preview
// URLs. Must be called before the server starts serving.
func (s *Server) SetPreviewSigner(signer *previewtoken.Signer) {
	s.previewTokenSigner = signer
}

func (s *Server) previewSigner() *previewtoken.Signer {
	return s.previewTokenSigner
}

// GetSandboxPreviewUrl implements AgentsServiceHandler.GetSandboxPreviewUrl via ConnectRPC.
//
// Generates an HMAC-SHA256 signed preview URL for a sandbox port. The token is
// embedded in the URL itself so it can be shared directly without custom headers
// (iframe embeds, link sharing, third-party tools).
//
// REST: POST /v1/sandbox/instances/{sandbox_id}/preview-url
// Body: { "port": 3000, "expires_in_seconds": 3600 }
func (s *Server) GetSandboxPreviewUrl(
	ctx context.Context,
	req *connect.Request[agentspb.GetSandboxPreviewUrlRequest],
) (*connect.Response[agentspb.GetSandboxPreviewUrlResponse], error) {
	if s.sandboxMgr == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errSandboxNotEnabled)
	}

	signer := s.previewSigner()
	if signer == nil {
		return nil, connect.NewError(connect.CodeUnimplemented,
			fmt.Errorf("signed preview URLs are not configured (set EVS_SANDBOX_PREVIEW_TOKEN_SECRET)"))
	}

	sandboxID := req.Msg.GetSandboxId()
	if sandboxID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("sandbox_id is required"))
	}

	port := int(req.Msg.GetPort())
	if port < 1 || port > 65535 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("port must be between 1 and 65535"))
	}

	ttlSecs := int(req.Msg.GetExpiresInSeconds())
	if ttlSecs <= 0 {
		ttlSecs = 3600 // default 1 hour
	}
	if ttlSecs > 86400 {
		ttlSecs = 86400 // max 24 hours
	}
	ttl := time.Duration(ttlSecs) * time.Second

	// Resolve sandbox to get tenant and short code for subdomain construction.
	inst, err := s.resolveSandboxInstanceByIDOrName(ctx, sandboxID)
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("sandbox not found: %s", sandboxID))
	}

	// Build subdomain: shortCode-port (e.g. "xK3p9q2A-3000") when shortCode is set,
	// else sbx-{tail8}-port. Mirrors sandbox/manager.go ExposePort subdomain logic.
	shortCode := inst.ShortCode
	var subdomain string
	if shortCode != "" {
		subdomain = shortCode + "-" + strconv.Itoa(port)
	} else {
		id := inst.ID
		if len(id) > 8 {
			id = id[len(id)-8:]
		}
		subdomain = "sbx-" + id + "-" + strconv.Itoa(port)
	}

	// Build base URL from server's port exposure config.
	baseURL := s.buildPortURLForSubdomain(subdomain)

	// Sign the token with subdomain, sandbox ID, tenant, port, and expiry.
	claims := previewtoken.Claims{
		SandboxID: inst.ID,
		Subdomain: subdomain,
		TenantID:  inst.TenantID,
		Port:      port,
	}
	token, err := signer.Sign(claims, ttl)
	if err != nil {
		logger.WithFields("sandbox_id", inst.ID, "error", err.Error()).
			Error("GetSandboxPreviewUrl: sign token failed")
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("failed to generate preview token"))
	}

	signedURL := baseURL + "?" + previewtoken.QueryParam + "=" + token
	expiresAt := time.Now().Add(ttl).UTC().Format(time.RFC3339)

	return connect.NewResponse(&agentspb.GetSandboxPreviewUrlResponse{
		Url:       signedURL,
		ExpiresAt: expiresAt,
	}), nil
}

// buildPortURLForSubdomain constructs the preview URL for a given subdomain using
// the server's configured port exposure domain and TLS settings.
func (s *Server) buildPortURLForSubdomain(subdomain string) string {
	scheme := "http"
	if s.portExposureTLSEnabled {
		scheme = "https"
	}
	baseDomain := s.portExposureBaseDomain
	if baseDomain == "" {
		baseDomain = "localhost"
	}
	defaultPort := "80"
	if s.portExposureTLSEnabled {
		defaultPort = "443"
	}
	if s.portExposureListenPort != "" && s.portExposureListenPort != defaultPort {
		return scheme + "://" + subdomain + "." + baseDomain + ":" + s.portExposureListenPort
	}
	return scheme + "://" + subdomain + "." + baseDomain
}
