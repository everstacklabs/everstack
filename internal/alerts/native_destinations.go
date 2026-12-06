package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"github.com/google/uuid"
)

func IsNativeDestination(kind string) bool {
	switch kind {
	case "slack", "discord", "teams", "pagerduty", "google_chat":
		return true
	}
	return false
}

func (t *NotificationTargetRecord) DestinationReference() string {
	return encryption.Reference("alert_destination_credentials", t.ID, t.TargetType)
}

var (
	routingKeyPattern  = regexp.MustCompile("^[a-zA-Z0-9]{32}$")
	slackWebhookPath   = regexp.MustCompile("^/services/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$")
	discordWebhookPath = regexp.MustCompile("^/api/(v[0-9]+/)?webhooks/[0-9]+/[A-Za-z0-9._-]+$")
	googleWebhookPath  = regexp.MustCompile("^/v1/spaces/[A-Za-z0-9_-]+/messages$")
)

func ValidateDestinationCredential(kind, credential string) error {
	if kind == "pagerduty" {
		if routingKeyPattern.MatchString(credential) {
			return nil
		}
		return errors.New("enter a 32-character PagerDuty Events API v2 routing key")
	}
	invalid := errors.New("enter an HTTPS incoming webhook URL for the selected provider")
	u, err := url.Parse(credential)
	if err != nil || len(credential) > 8192 || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") || u.Fragment != "" || httpclient.ValidateEgressURL(credential) != nil {
		return invalid
	}
	host := strings.ToLower(u.Hostname())
	switch kind {
	case "slack":
		if (host == "hooks.slack.com" || host == "hooks.slack-gov.com") && slackWebhookPath.MatchString(u.EscapedPath()) && u.RawQuery == "" {
			return nil
		}
	case "discord":
		if (host == "discord.com" || host == "discordapp.com") && discordWebhookPath.MatchString(u.EscapedPath()) && u.RawQuery == "" {
			return nil
		}
	case "google_chat":
		if host == "chat.googleapis.com" && googleWebhookPath.MatchString(u.EscapedPath()) && u.Query().Get("key") != "" && u.Query().Get("token") != "" {
			return nil
		}
	case "teams":
		if (strings.HasSuffix(host, ".logic.azure.com") || strings.HasSuffix(host, ".api.powerplatform.com")) && strings.Contains(u.Path, "/workflows/") && strings.Contains(u.Path, "/triggers/") && strings.HasSuffix(u.Path, "/invoke") {
			return nil
		}
	}
	return invalid
}

func (n *NotificationRouter) SetDestinationCipher(cipher *encryption.CredentialCipher) {
	n.destinationCipher = cipher
}

func limitText(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func (n *NotificationRouter) sendNative(ctx context.Context, target *NotificationTargetRecord, message, severity, action, incident string) error {
	credential, err := n.destinationCipher.DecryptFor(target.TenantID, target.DestinationReference(), target.DestinationCiphertext.String)
	if err != nil || ValidateDestinationCredential(target.TargetType, credential) != nil {
		return errors.New("destination credential unavailable or invalid")
	}
	endpoint := credential
	var body map[string]any
	switch target.TargetType {
	case "slack":
		body = map[string]any{"text": "Everstack alert", "blocks": []any{map[string]any{"type": "section", "text": map[string]any{"type": "plain_text", "text": limitText(message, 3000)}}}}
	case "discord":
		body = map[string]any{"content": limitText(message, 1000), "allowed_mentions": map[string]any{"parse": []string{}}}
	case "google_chat":
		body = map[string]any{"text": strings.ReplaceAll(limitText(message, 4000), "<", "‹")}
	case "teams":
		card := map[string]any{"type": "AdaptiveCard", "version": "1.2", "body": []any{map[string]any{"type": "TextBlock", "wrap": true, "text": limitText(message, 4000)}}}
		body = map[string]any{"type": "message", "attachments": []any{map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "content": card}}}
	case "pagerduty":
		endpoint = "https://events.pagerduty.com/v2/enqueue"
		body = map[string]any{"routing_key": credential, "event_action": action, "dedup_key": "everstack:" + target.ID + ":" + incident}
		if action == "trigger" {
			body["payload"] = map[string]any{"summary": limitText(message, 256), "source": "Everstack", "severity": severity}
		}
	default:
		return errors.New("unsupported alert destination")
	}
	if httpclient.ValidateEgressURL(endpoint) != nil {
		return errors.New("destination URL is unavailable")
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return errors.New("could not encode alert")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return errors.New("invalid destination request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.httpClient.Do(req)
	if err != nil {
		return errors.New("could not reach the destination")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxWebhookDrainBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("destination returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (n *NotificationRouter) testNative(ctx context.Context, target *NotificationTargetRecord) error {
	incident := "test:" + uuid.NewString()
	if err := n.sendNative(ctx, target, "Test alert from Everstack", "info", "trigger", incident); err != nil {
		return err
	}
	if target.TargetType == "pagerduty" {
		return n.sendNative(ctx, target, "Test completed", "info", "resolve", incident)
	}
	return nil
}
