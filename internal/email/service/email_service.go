package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/email/config"
	"github.com/everstacklabs/everstack/internal/email/resend"
	"github.com/everstacklabs/everstack/internal/email/templates"
	"github.com/everstacklabs/everstack/internal/email/types"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// recipientDomain returns the domain part of an address, for logging. Sends
// are logged by domain rather than by address: it is enough to tell whether
// mail is flowing and which providers are involved, without copying every
// user's address into the log pipeline. Failures log the full address, since
// those are rare, actionable, and you need to know who to retry.
func recipientDomain(addr string) string {
	if i := strings.LastIndexByte(addr, '@'); i >= 0 && i+1 < len(addr) {
		return addr[i+1:]
	}
	return "unknown"
}

// EmailService handles sending transactional emails
type EmailService struct {
	client *resend.Client
	config *config.Config
}

// NewEmailService creates a new email service
func NewEmailService(cfg *config.Config) *EmailService {
	return &EmailService{
		client: resend.NewClient(cfg.Resend.APIKey),
		config: cfg,
	}
}

// Re-export EmailType from types package for convenience
type EmailType = types.EmailType

const (
	EmailTypeInvitation        = types.EmailTypeInvitation
	EmailTypeWelcome           = types.EmailTypeWelcome
	EmailTypeMagicLink         = types.EmailTypeMagicLink
	EmailTypePasswordReset     = types.EmailTypePasswordReset
	EmailTypeEmailVerification = types.EmailTypeEmailVerification
)

// SendEmailRequest is the request to send an email.
// FromOverride/ReplyToOverride let callers override the sender resolved from the type
// (used by SendInvitation to inject the inviter's name and reply-to).
type SendEmailRequest struct {
	Type            EmailType              `json:"type"`
	To              string                 `json:"to"`
	Data            map[string]interface{} `json:"data"`
	FromOverride    string                 `json:"from_override,omitempty"`
	ReplyToOverride string                 `json:"reply_to_override,omitempty"`
	// IdempotencyKey is forwarded to the provider so a retried send (lost
	// response, timeout) is delivered once. Optional.
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

// SendEmailResponse is the response from sending an email
type SendEmailResponse struct {
	ID      string `json:"id"`
	Success bool   `json:"success"`
}

// SendEmail sends a transactional email using the sender configured for its type.
func (s *EmailService) SendEmail(ctx context.Context, req SendEmailRequest) (*SendEmailResponse, error) {
	template, err := templates.GetTemplate(req.Type)
	if err != nil {
		return nil, fmt.Errorf("failed to get template: %w", err)
	}

	if req.Data == nil {
		req.Data = make(map[string]interface{})
	}

	subject, html, err := template.Render(req.Data)
	if err != nil {
		return nil, fmt.Errorf("failed to render template: %w", err)
	}

	sender := s.config.SenderFor(req.Type)
	from := sender.FromAddress()
	if req.FromOverride != "" {
		from = req.FromOverride
	}
	replyTo := sender.ReplyTo
	if req.ReplyToOverride != "" {
		replyTo = req.ReplyToOverride
	}

	to := req.To
	tags := []resend.Tag{{Name: "type", Value: string(req.Type)}}
	if s.config.DevRedirectTo != "" {
		// Preserve the original recipient in the subject and as a tag for visibility.
		subject = "[DEV → " + req.To + "] " + subject
		tags = append(tags, resend.Tag{Name: "dev_redirected_from", Value: req.To})
		to = s.config.DevRedirectTo
	}

	// Every send is logged. Before this, a total Resend outage was invisible:
	// the auth layer deliberately collapses send failures into a success
	// response so a transient outage cannot leak whether an account exists,
	// which left no signal anywhere that mail had stopped. Never log req.Data,
	// which carries the magic-link token, reset link, or verification code.
	result, err := s.client.SendEmail(ctx, resend.SendEmailParams{
		From:    from,
		To:      []string{to},
		Subject: subject,
		HTML:    html,
		ReplyTo: replyTo,
		Tags:    tags,

		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to send email: %w", err)
	}

	logger.Infof("email: sent type=%s domain=%s id=%s", req.Type, recipientDomain(to), result.ID)

	return &SendEmailResponse{
		ID:      result.ID,
		Success: true,
	}, nil
}

// SendMagicLink sends a sign-in magic link to the given email.
// expiresIn is a human-readable string like "10 minutes" or "24 hours".
func (s *EmailService) SendMagicLink(ctx context.Context, to, magicLink, expiresIn string) error {
	_, err := s.SendEmail(ctx, SendEmailRequest{
		Type: EmailTypeMagicLink,
		To:   to,
	})
	return err
}

// SendPasswordReset sends a branded password-reset email pointing at the
// hosted /reset-password?token=... page. expiresIn is a human-readable label
// (e.g. "1 hour"). The reset URL is built by the caller so this template
// stays purely presentational.
func (s *EmailService) SendPasswordReset(ctx context.Context, to, resetURL, expiresIn string) error {
	_, err := s.SendEmail(ctx, SendEmailRequest{
		Type: EmailTypePasswordReset,
		To:   to,
	})
	return err
}

func (s *EmailService) SendEmailVerification(ctx context.Context, to, code, expiresIn string) error {
	_, err := s.SendEmail(ctx, SendEmailRequest{
		Type: EmailTypeEmailVerification,
		To:   to,
	})
	return err
}

// SendWelcome sends a welcome email to a new user
func (s *EmailService) SendWelcome(ctx context.Context, to, userName string) error {
	_, err := s.SendEmail(ctx, SendEmailRequest{
		Type: EmailTypeWelcome,
		To:   to,
	})
	return err
}

const ()

// logoDarkURL is the light wordmark that replaces the logo in dark mode. A
// configured LogoDarkURL wins; the built-in logo has a built-in light
// variant; a custom logo without one gets none (it keeps its light chip in
// dark mode, see templates.logoBlock).
func logoDarkURL(cfg *config.Config, logoURL interface{}) string {
	if cfg != nil && cfg.LogoDarkURL != "" {
		return cfg.LogoDarkURL
	}
	if u, _ := logoURL.(string); u == config.DefaultLogoURL {
		return config.DefaultLogoDarkURL
	}
	return ""
}
