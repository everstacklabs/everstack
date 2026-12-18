package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/everstacklabs/everstack/internal/services/encryption"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/everstacklabs/everstack/internal/channels"
	"github.com/everstacklabs/everstack/internal/email"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/everstacklabs/everstack/internal/providers/httpclient"
)

// webhookTimeout bounds one webhook delivery.
const webhookTimeout = 10 * time.Second

// maxWebhookDrainBytes bounds how much of a webhook reply is read (and
// discarded) so the connection can be reused; nothing reads the body.
const maxWebhookDrainBytes = 64 << 10

// newWebhookClient returns the client webhook targets are called through.
// The URL is tenant-supplied, so it is the provider egress client: on a
// gateway that serves more than one tenant it only dials public addresses
// and ignores environment proxies. Redirects are never followed: a webhook
// delivery has no use for one, and following it would let the tenant's
// server steer the gateway to another address.
func newWebhookClient() *http.Client {
	client := httpclient.NewEgressClient(webhookTimeout)
	client.CheckRedirect = httpclient.RefuseRedirects
	return client
}

// Severity → color mapping (hex RGB as int for embeds).
const (
	colorCritical = 0xDC2626 // red-600
	colorWarning  = 0xF59E0B // amber-500
	colorInfo     = 0x3B82F6 // blue-500
	colorResolved = 0x22C55E // green-500
)

// ChannelNotifier sends rich OutboundMessages to a channel connector. The
// connector must belong to tenantID: a target's channel config ID is stored
// data, and sending through another tenant's bot must be refused.
type ChannelNotifier interface {
	SendRichNotificationForTenant(ctx context.Context, tenantID, channelConfigID, channelRef string, msg channels.OutboundMessage) error
}

// AlertEmailSender is the alert-only part of email.Sender.
type AlertEmailSender interface {
	SendAlert(context.Context, email.AlertParams) error
}

// SetEmailSender configures optional outbound alert email before starting workers.
func (n *NotificationRouter) SetEmailSender(sender AlertEmailSender) { n.emailSender = sender }

// NotificationRouter dispatches alert notifications to the appropriate target.
type NotificationRouter struct {
	destinationCipher *encryption.CredentialCipher
	store             AlertStore
	emailSender       AlertEmailSender
	emailWarning      sync.Once
	channelMgr        ChannelNotifier
	httpClient        *http.Client
	dashboardURL      string // optional base URL for deep-linking (e.g. "https://app.everstack.ai")
}

// NewNotificationRouter creates a new NotificationRouter.
func NewNotificationRouter(store AlertStore, channelMgr ChannelNotifier, dashboardURL string) *NotificationRouter {
	return &NotificationRouter{
		store:        store,
		channelMgr:   channelMgr,
		httpClient:   newWebhookClient(),
		dashboardURL: strings.TrimRight(dashboardURL, "/"),
	}
}

// alertURL returns a deep-link to the alerts page, or empty if no dashboard URL is configured.
func (n *NotificationRouter) alertURL(ruleID string) string {
	if n.dashboardURL == "" {
		return ""
	}
	return fmt.Sprintf("%s/observability/alerts?rule=%s", n.dashboardURL, ruleID)
}

// NotifyFiring sends a "firing" notification for a rule to all linked targets.
// Returns the number of targets that were successfully notified.
func (n *NotificationRouter) NotifyFiring(ctx context.Context, rule *AlertRuleRecord, metricValue float64) int {
	return n.notifyFiring(ctx, rule, metricValue, rule.ID)
}

func (n *NotificationRouter) notifyFiring(ctx context.Context, rule *AlertRuleRecord, metricValue float64, incident string) int {
	ctx = WithEntitlementPass(ctx)
	if !n.ruleEffective(ctx, rule) {
		return 0
	}
	targets, err := n.store.GetTargetsForRule(ctx, rule.ID, rule.TenantID)
	if err != nil {
		logger.WithError(err).Warn("alerts: failed to get targets for rule")
		return 0
	}

	if len(targets) == 0 {
		logger.WithFields("rule", rule.Name, "rule_id", rule.ID).
			Warn("alerts: rule has no notification targets linked: add targets in Alerts → Targets and link them to this rule")
		return 0
	}

	severity := rule.Severity
	delivered := 0

	for _, target := range targets {
		if target.TargetType == "email" && emailSkipped(ctx) {
			continue
		}
		if err := CheckTargetType(ctx, rule.TenantID, target.TargetType); err != nil {
			continue
		}
		if !severityMeetsMin(severity, target.MinSeverity) {
			logger.WithFields("rule", rule.Name, "target", target.Name, "rule_severity", severity, "target_min_severity", target.MinSeverity).
				Debug("alerts: skipping target: rule severity below target minimum")
			continue
		}
		if err := n.sendFiring(ctx, target, rule, metricValue, incident); err != nil {
			if emailDeliverySkipped(err) || errors.Is(err, errIncidentClosed) {
				continue
			}
			logger.WithFields("rule", rule.Name, "target", target.Name, "target_type", target.TargetType).
				WithError(err).Warn("alerts: failed to deliver notification")
		} else {
			delivered++
		}
	}
	return delivered
}

// Details is a notification about one event with content of its own, for
// event-driven rules (an issue, an eval regression), instead of the metric
// sentence NotifyFiring builds. Every string is shown as given: callers pass
// text already scrubbed for an outside reader.
type Details struct {
	// EventID is stable across retries of an event-driven notification.
	EventID string
	// Headline says what happened: "New issue", "Issue regressed".
	Headline string
	// Subject is what it happened to (an issue title, an eval run), shown
	// as code so chat platforms render it literally.
	Subject string
	// Fields are short facts, in order: events, users, provider, model.
	Fields []DetailField
	// Link opens it in the console; "" leaves the link out.
	Link string
	// Data is sent to webhook targets as the "details" object, for
	// receivers that parse the payload. Keep it to the same facts.
	Data map[string]any
}

// DetailField is one fact in a Details notification.
type DetailField struct {
	Name, Value string
}

// NotifyDetails sends a details notification for a rule to all linked
// targets. Returns the number of targets that were successfully notified.
func (n *NotificationRouter) NotifyDetails(ctx context.Context, rule *AlertRuleRecord, d Details) int {
	ctx = WithEntitlementPass(ctx)
	if !n.ruleEffective(ctx, rule) {
		return 0
	}
	targets, err := n.store.GetTargetsForRule(ctx, rule.ID, rule.TenantID)
	if err != nil {
		logger.WithError(err).Warn("alerts: failed to get targets for rule")
		return 0
	}
	if len(targets) == 0 {
		logger.WithFields("rule", rule.Name, "rule_id", rule.ID).
			Debug("alerts: rule has no notification targets linked")
		return 0
	}
	// Targets are sent to at once: one slow webhook must not hold up the
	// others, or use up the caller's budget for them.
	var (
		wg        sync.WaitGroup
		delivered atomic.Int32
	)
	for _, target := range targets {
		if err := CheckTargetType(ctx, rule.TenantID, target.TargetType); err != nil {
			continue
		}
		if !severityMeetsMin(rule.Severity, target.MinSeverity) {
			continue
		}
		wg.Add(1)
		go func(target *NotificationTargetRecord) {
			defer wg.Done()
			var err error
			switch target.TargetType {
			case "email":
				err = n.sendEmail(ctx, target, rule, "details", d)
			case "channel":
				err = n.sendViaChannel(ctx, target, buildDetailsMessage(rule, d))
			case "webhook":
				err = n.sendWebhookPayload(ctx, target, formatDetailsPlaintext(rule, d), d.Data)
			default:
				eventID := d.EventID
				// Issue notifications are one-shot events stored as resolved.
				if strings.HasPrefix(rule.Metric, IssueMetricPrefix) {
					eventID = ""
				}
				err = n.sendIncidentTrigger(ctx, target, formatDetailsPlaintext(rule, d), rule.Severity, eventID, rule.ID+":"+d.EventID)
			}
			if err != nil {
				if emailDeliverySkipped(err) || errors.Is(err, errIncidentClosed) {
					return
				}
				logger.WithFields("rule", rule.Name, "target", target.Name, "target_type", target.TargetType).
					WithError(err).Warn("alerts: failed to deliver notification")
				return
			}
			delivered.Add(1)
		}(target)
	}
	wg.Wait()
	return int(delivered.Load())
}

// inlineCode renders text as an inline code span for Slack, Discord and
// Telegram markdown: backticks inside are replaced so the text cannot close
// the span, and line breaks are flattened.
func inlineCode(s string) string {
	s = strings.ReplaceAll(s, "`", "'")
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return ""
	}
	return "`" + s + "`"
}

// detailsTitle names the rule and what happened, once when the rule is
// named after it ("New issue", not "New issue: New issue").
func detailsTitle(rule *AlertRuleRecord, d Details) string {
	if d.Headline == "" || strings.EqualFold(strings.TrimSpace(rule.Name), strings.TrimSpace(d.Headline)) {
		return rule.Name
	}
	return rule.Name + ": " + d.Headline
}

func buildDetailsMessage(rule *AlertRuleRecord, d Details) channels.OutboundMessage {
	emoji := severityEmoji(rule.Severity)
	title := detailsTitle(rule, d)
	var b strings.Builder
	fmt.Fprintf(&b, "%s *%s*\n", emoji, title)
	if d.Subject != "" {
		fmt.Fprintf(&b, "\n%s\n", inlineCode(d.Subject))
	}
	if len(d.Fields) > 0 {
		parts := make([]string, 0, len(d.Fields))
		for _, f := range d.Fields {
			parts = append(parts, fmt.Sprintf("*%s:* %s", f.Name, f.Value))
		}
		fmt.Fprintf(&b, "\n%s\n", strings.Join(parts, "  ·  "))
	}
	fmt.Fprintf(&b, "\n%s", buildTags(rule))
	if d.Link != "" {
		fmt.Fprintf(&b, "\n\n<%s|Open in Everstack>", d.Link)
	}
	return channels.OutboundMessage{
		Text: fmt.Sprintf("%s %s", emoji, title),
		Embeds: []channels.Embed{{
			Color:       severityColor(rule.Severity),
			Description: b.String(),
		}},
	}
}

func formatDetailsPlaintext(rule *AlertRuleRecord, d Details) string {
	var b strings.Builder
	b.WriteString(detailsTitle(rule, d))
	if d.Subject != "" {
		fmt.Fprintf(&b, ": %s", strings.Join(strings.Fields(d.Subject), " "))
	}
	for i, f := range d.Fields {
		sep := ", "
		if i == 0 {
			sep = " ("
		}
		fmt.Fprintf(&b, "%s%s %s", sep, strings.ToLower(f.Name), f.Value)
		if i == len(d.Fields)-1 {
			b.WriteString(")")
		}
	}
	fmt.Fprintf(&b, " [severity:%s category:%s]", rule.Severity, rule.Category)
	if d.Link != "" {
		fmt.Fprintf(&b, " %s", d.Link)
	}
	return b.String()
}

// NotifyResolved sends a "resolved" notification for a rule.
func (n *NotificationRouter) NotifyResolved(ctx context.Context, rule *AlertRuleRecord) {
	ctx = WithEntitlementPass(ctx)
	if !n.ruleEffective(ctx, rule) {
		return
	}
	targets, err := n.store.GetTargetsForRule(ctx, rule.ID, rule.TenantID)
	if err != nil {
		logger.WithError(err).Warn("alerts: failed to get targets for resolution")
		return
	}

	if len(targets) == 0 {
		return
	}

	for _, target := range targets {
		// PagerDuty receives durable metric transitions from the database queue.
		if target.TargetType == "pagerduty" || !severityMeetsMin(rule.Severity, target.MinSeverity) {
			continue
		}

		if err := CheckTargetType(ctx, rule.TenantID, target.TargetType); err != nil {
			continue
		}
		if err := n.sendResolved(ctx, target, rule); err != nil {
			if emailDeliverySkipped(err) {
				continue
			}
			logger.WithFields("rule", rule.Name, "target", target.Name, "target_type", target.TargetType).
				WithError(err).Warn("alerts: failed to deliver resolution notification")
		}
	}
}

// SendTestNotification sends a test message to a single target.
func (n *NotificationRouter) SendTestNotification(ctx context.Context, target *NotificationTargetRecord) error {
	if err := CheckTargetType(ctx, target.TenantID, target.TargetType); err != nil {
		return err
	}
	switch target.TargetType {
	case "channel":
		return n.sendViaChannel(ctx, target, channels.OutboundMessage{
			Text: "Everstack Alert: Test Notification",
			Embeds: []channels.Embed{{
				Color:       colorInfo,
				Description: "🔔 *Test Notification*\n\nThis target is configured correctly and receiving alerts.",
			}},
		})
	case "webhook":
		return n.sendViaWebhook(ctx, target, "Everstack Alert: Test Notification: this target is working correctly.")
	case "email":
		return n.sendEmail(ctx, target, &AlertRuleRecord{ID: target.ID, TenantID: target.TenantID, Name: target.Name, Severity: "info"}, "test", Details{})
	default:
		return n.testNative(ctx, target)
	}
}

// ── Firing ──────────────────────────────────────────────────────────

func (n *NotificationRouter) sendFiring(ctx context.Context, target *NotificationTargetRecord, rule *AlertRuleRecord, metricValue float64, incident string) error {
	switch target.TargetType {
	case "channel":
		return n.sendViaChannel(ctx, target, n.buildFiringMessage(rule, metricValue))
	case "webhook":
		return n.sendViaWebhook(ctx, target, formatFiringPlaintext(rule, metricValue))
	case "email":
		return n.sendEmail(ctx, target, rule, "firing", Details{
			EventID: incident,
			Subject: fmt.Sprintf("The value of %s is %.2f, which %s the threshold of %.2f over %s.", strings.ReplaceAll(rule.Metric, "_", " "), metricValue, operatorVerb(rule.Operator), rule.Threshold, formatDuration(rule.DurationSeconds)),
			Fields:  []DetailField{{Name: "Value", Value: fmt.Sprintf("%.2f", metricValue)}, {Name: "Threshold", Value: fmt.Sprintf("%.2f", rule.Threshold)}},
		})
	default:
		eventID := incident
		if eventID == rule.ID {
			eventID = ""
		}
		return n.sendIncidentTrigger(ctx, target, formatFiringPlaintext(rule, metricValue), rule.Severity, eventID, incident)
	}
}

func (n *NotificationRouter) sendResolved(ctx context.Context, target *NotificationTargetRecord, rule *AlertRuleRecord) error {
	switch target.TargetType {
	case "channel":
		return n.sendViaChannel(ctx, target, n.buildResolvedMessage(rule))
	case "webhook":
		return n.sendViaWebhook(ctx, target, fmt.Sprintf("Resolved: %s: the condition is no longer breaching the threshold.", rule.Name))
	case "email":
		return n.sendEmail(ctx, target, rule, "resolved", Details{Subject: "The condition is no longer breaching the threshold."})
	default:
		return n.sendNative(ctx, target, "Recovered: "+rule.Name, rule.Severity, "resolve", rule.ID)
	}
}

// ── Channel delivery ────────────────────────────────────────────────

func (n *NotificationRouter) sendViaChannel(ctx context.Context, target *NotificationTargetRecord, msg channels.OutboundMessage) error {
	if n.channelMgr == nil {
		return fmt.Errorf("channel manager not available: channels service may not be initialized")
	}
	if !target.ChannelConfigID.Valid {
		return fmt.Errorf("channel config ID not set on target %q (%s): edit the target and select a channel integration", target.Name, target.ID)
	}
	if !target.PlatformChannelRef.Valid || target.PlatformChannelRef.String == "" {
		return fmt.Errorf("platform channel/room not set on target %q: edit the target and select a channel", target.Name)
	}

	logger.WithFields("target", target.Name, "channel_config_id", target.ChannelConfigID.String, "channel_ref", target.PlatformChannelRef.String).
		Debug("alerts: sending channel notification")

	err := n.channelMgr.SendRichNotificationForTenant(ctx, target.TenantID, target.ChannelConfigID.String, target.PlatformChannelRef.String, msg)
	if err != nil {
		logger.WithFields("target", target.Name, "channel_config_id", target.ChannelConfigID.String, "channel_ref", target.PlatformChannelRef.String).WithError(err).
			Warn("alerts: failed to send channel notification: verify the bot has Send Messages permission in this channel")
		return err
	}
	return nil
}

// ── Webhook delivery ────────────────────────────────────────────────

func (n *NotificationRouter) sendViaWebhook(ctx context.Context, target *NotificationTargetRecord, message string) error {
	return n.sendWebhookPayload(ctx, target, message, nil)
}

// sendWebhookPayload posts {"text", "message"} plus, when details is set, a
// "details" object with the same facts for receivers that parse them.
func (n *NotificationRouter) sendWebhookPayload(ctx context.Context, target *NotificationTargetRecord, message string, details map[string]any) error {
	if !target.WebhookURL.Valid {
		return fmt.Errorf("webhook URL not set on target %s", target.ID)
	}
	// Rows saved before save-time validation existed are checked here too.
	// The returned errors reach the tenant (the test-notification reply), so
	// on a managed gateway they carry no address or host detail. Logs omit
	// raw transport errors, which can include credentials in the URL.
	if err := httpclient.ValidateEgressURL(target.WebhookURL.String); err != nil {
		logger.WithFields("target", target.Name, "target_id", target.ID).
			Warn("alerts: webhook URL rejected")
		return httpclient.TenantEgressError(err)
	}

	body := map[string]any{
		"text":    message,
		"message": message,
	}
	if len(details) > 0 {
		body["details"] = details
	}
	payload, _ := json.Marshal(body)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.WebhookURL.String, bytes.NewReader(payload))
	if err != nil {
		logger.WithFields("target", target.Name, "target_id", target.ID).
			Warn("alerts: webhook request could not be built")
		return httpclient.TenantEgressError(fmt.Errorf("create webhook request: %w", err))
	}
	req.Header.Set("Content-Type", "application/json")

	// Tenant headers cannot redirect the request: the dialled address comes
	// from the URL (net/http ignores a Host entry in Header), and the guard
	// checks that address.
	if len(target.WebhookHeaders) > 0 {
		var headers map[string]string
		if json.Unmarshal(target.WebhookHeaders, &headers) == nil {
			for k, v := range headers {
				req.Header.Set(k, v)
			}
		}
	}

	resp, err := n.httpClient.Do(req)
	if err != nil {
		logger.WithFields("target", target.Name, "target_id", target.ID, "blocked", httpclient.EgressBlocked(err)).
			Warn("alerts: webhook delivery failed")
		return httpclient.TenantEgressError(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxWebhookDrainBytes))

	if httpclient.IsRedirectStatus(resp.StatusCode) {
		logger.WithFields("target", target.Name, "target_id", target.ID, "status", resp.StatusCode).
			Warn("alerts: webhook answered with a redirect, not followed")
		return fmt.Errorf("webhook returned redirect status %d; redirects are not followed", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	return nil
}

// ── Message builders ────────────────────────────────────────────────

func (n *NotificationRouter) buildFiringMessage(rule *AlertRuleRecord, metricValue float64) channels.OutboundMessage {
	color := severityColor(rule.Severity)
	emoji := severityEmoji(rule.Severity)

	var b strings.Builder

	// Title line
	fmt.Fprintf(&b, "%s *Alert triggered: %s*\n\n", emoji, rule.Name)

	// Metric sentence: factual, operator-focused
	fmt.Fprintf(&b, "The value of `%s` is *%.2f*, which %s the threshold of *%.2f* over *%s*.\n",
		rule.Metric, metricValue, operatorVerb(rule.Operator), rule.Threshold, formatDuration(rule.DurationSeconds))

	// Tags line: compact key:value pairs from filters + severity + category
	if tags := buildTags(rule); tags != "" {
		fmt.Fprintf(&b, "\n%s", tags)
	}

	// Deep link
	if link := n.alertURL(rule.ID); link != "" {
		fmt.Fprintf(&b, "\n\n<%s|View in Dashboard>", link)
	}

	return channels.OutboundMessage{
		Text: fmt.Sprintf("%s Alert triggered: %s", emoji, rule.Name),
		Embeds: []channels.Embed{{
			Color:       color,
			Description: b.String(),
		}},
	}
}

func (n *NotificationRouter) buildResolvedMessage(rule *AlertRuleRecord) channels.OutboundMessage {
	var b strings.Builder

	fmt.Fprintf(&b, "✅ *Alert recovered: %s*\n\n", rule.Name)
	fmt.Fprintf(&b, "The value of `%s` is no longer breaching the threshold of *%.2f*.\n",
		rule.Metric, rule.Threshold)

	if tags := buildTags(rule); tags != "" {
		fmt.Fprintf(&b, "\n%s", tags)
	}

	if link := n.alertURL(rule.ID); link != "" {
		fmt.Fprintf(&b, "\n\n<%s|View in Dashboard>", link)
	}

	return channels.OutboundMessage{
		Text: fmt.Sprintf("✅ Alert recovered: %s", rule.Name),
		Embeds: []channels.Embed{{
			Color:       colorResolved,
			Description: b.String(),
		}},
	}
}

// buildTags extracts scope tags from rule filters + metadata into a compact tag line.
// Output: `severity:warning  category:performance  model:gpt-4  provider:openai  env:production`
func buildTags(rule *AlertRuleRecord) string {
	var tags []string
	tags = append(tags, "`severity:"+rule.Severity+"`")
	if rule.Category != "" {
		tags = append(tags, "`category:"+rule.Category+"`")
	}

	// Extract dimension filters (model, provider, environment, user_id, session_id)
	if len(rule.Filters) > 0 {
		var filters map[string]interface{}
		if json.Unmarshal(rule.Filters, &filters) == nil {
			for _, key := range []string{"model", "provider", "environment", "user_id", "session_id"} {
				if v, ok := filters[key].(string); ok && v != "" {
					tag := key
					if key == "environment" {
						tag = "env"
					}
					tags = append(tags, "`"+tag+":"+v+"`")
				}
			}
		}
	}

	return strings.Join(tags, "  ")
}

// operatorVerb returns a human-readable verb for the threshold comparison.
func operatorVerb(op string) string {
	switch op {
	case ">":
		return "is above"
	case ">=":
		return "is at or above"
	case "<":
		return "is below"
	case "<=":
		return "is at or below"
	default:
		return "breaches"
	}
}

// formatFiringPlaintext returns a plain-text fallback for webhooks.
func formatFiringPlaintext(rule *AlertRuleRecord, metricValue float64) string {
	return fmt.Sprintf(
		"Alert triggered: %s: %s is %.2f, which %s the threshold of %.2f over %s [severity:%s category:%s]",
		rule.Name, rule.Metric, metricValue, operatorVerb(rule.Operator), rule.Threshold,
		formatDuration(rule.DurationSeconds), rule.Severity, rule.Category,
	)
}

func severityColor(severity string) int {
	switch severity {
	case "critical":
		return colorCritical
	case "warning":
		return colorWarning
	default:
		return colorInfo
	}
}

func severityEmoji(severity string) string {
	switch severity {
	case "critical":
		return "🚨"
	case "warning":
		return "⚠️"
	default:
		return "🔵"
	}
}

func formatDuration(seconds int32) string {
	if seconds >= 3600 {
		return fmt.Sprintf("%dh", seconds/3600)
	}
	if seconds >= 60 {
		return fmt.Sprintf("%dm", seconds/60)
	}
	return fmt.Sprintf("%ds", seconds)
}

// severityMeetsMin checks if the alert severity is at least as severe as the target's minimum.
func severityMeetsMin(alertSeverity, minSeverity string) bool {
	order := map[string]int{"critical": 3, "warning": 2, "info": 1}
	return order[alertSeverity] >= order[minSeverity]
}
