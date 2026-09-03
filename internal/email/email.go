// Package email is the entry point to outbound transactional email.
// Callers construct a Sender with NewSenderFromEnv; the subpackages holding
// the provider client, templates, and rendering stay unexported.
//
// This lives under internal/ rather than services/ so the gateway binary can
// reach it. The gateway hosts the builtin self-hosted auth server, which needs
// to send magic-link and invitation mail, and cmd/ cannot import services/.
// services/email remains as a thin alias so existing cloud callers are
// unaffected.
package email

import (
	"context"
	"os"

	"github.com/everstacklabs/everstack/internal/email/config"
	"github.com/everstacklabs/everstack/internal/email/service"
)

// Re-export the rich-parameter structs so callers can construct them without
// reaching into the internal/service package directly.
type ()

// Sender is the public interface other services depend on for sending email.
// Add methods here as needed; the underlying implementation lives in internal/service.
type Sender interface {
	SendMagicLink(ctx context.Context, to, magicLink, expiresIn string) error
	SendPasswordReset(ctx context.Context, to, resetURL, expiresIn string) error
	SendEmailVerification(ctx context.Context, to, code, expiresIn string) error
	SendWelcome(ctx context.Context, to, userName string) error
}

func NewSenderFromEnv() Sender {
	apiKey := os.Getenv("EVS_SERVICES_EMAIL_RESEND_API_KEY")
	if apiKey == "" {
		return nil
	}
	cfg := config.DefaultConfig()
	cfg.Resend.APIKey = apiKey
	if v := os.Getenv("EVS_SERVICES_EMAIL_CLOUD_URL"); v != "" {
		cfg.CloudURL = v
	}
	if v := os.Getenv("EVS_SERVICES_EMAIL_DOCS_URL"); v != "" {
		cfg.DocsURL = v
	}
	if v := os.Getenv("EVS_SERVICES_EMAIL_LOGO_URL"); v != "" {
		cfg.LogoURL = v
	}
	if v := os.Getenv("EVS_SERVICES_EMAIL_DEV_REDIRECT_TO"); v != "" {
		cfg.DevRedirectTo = v
	}
	return service.NewEmailService(cfg)
}
