package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// CronNotifier is the interface from the channels package that sends messages
// via an existing channel connector.
type CronNotifier interface {
	SendCronNotification(ctx context.Context, channelConfigID, channelRef, threadRef, message string) error
}

// NotificationRouter dispatches alert notifications to the appropriate target.
type NotificationRouter struct {
	store      AlertStore
	channelMgr CronNotifier
	httpClient *http.Client
}

// NewNotificationRouter creates a new NotificationRouter.
func NewNotificationRouter(store AlertStore, channelMgr CronNotifier) *NotificationRouter {
	return &NotificationRouter{
		store:      store,
		channelMgr: channelMgr,
	}
}

// NotifyFiring sends a "firing" notification for a rule to all linked targets.
func (n *NotificationRouter) NotifyFiring(ctx context.Context, rule *AlertRuleRecord, metricValue float64) {
	targets, err := n.store.GetTargetsForRule(ctx, rule.ID)
	if err != nil {
		logger.WithError(err).Warn("alerts: failed to get targets for rule")
		return
	}

	msg := formatFiringMessage(rule, metricValue)
	severity := rule.Severity

	for _, target := range targets {
		if !severityMeetsMin(severity, target.MinSeverity) {
			continue
		}
		n.sendToTarget(ctx, target, msg)
	}
}

// NotifyResolved sends a "resolved" notification for a rule.
func (n *NotificationRouter) NotifyResolved(ctx context.Context, rule *AlertRuleRecord) {
	targets, err := n.store.GetTargetsForRule(ctx, rule.ID)
	if err != nil {
		logger.WithError(err).Warn("alerts: failed to get targets for resolution")
		return
	}

	msg := fmt.Sprintf("✅ *Resolved*: %s\nThe condition is no longer breaching the threshold.", rule.Name)

	for _, target := range targets {
		n.sendToTarget(ctx, target, msg)
	}
}

// SendTestNotification sends a test message to a single target.
func (n *NotificationRouter) SendTestNotification(ctx context.Context, target *NotificationTargetRecord) error {
	msg := "🔔 Test notification from Everstack Alerts — this target is working correctly."
	return n.sendToTarget(ctx, target, msg)
}

func (n *NotificationRouter) sendToTarget(ctx context.Context, target *NotificationTargetRecord, message string) error {
	switch target.TargetType {
	case "channel":
		return n.sendViaChannel(ctx, target, message)
	case "webhook":
		return n.sendViaWebhook(ctx, target, message)
	case "email":
		logger.Info("alerts: email notifications not yet implemented")
		return nil
	default:
		return fmt.Errorf("unknown target type: %s", target.TargetType)
	}
}

func (n *NotificationRouter) sendViaChannel(ctx context.Context, target *NotificationTargetRecord, message string) error {
	if n.channelMgr == nil {
		return fmt.Errorf("channel manager not available")
	}
	if !target.ChannelConfigID.Valid {
		return fmt.Errorf("channel config ID not set on target %s", target.ID)
	}
	if !target.PlatformChannelRef.Valid || target.PlatformChannelRef.String == "" {
		return fmt.Errorf("platform channel/room not set on target %s — edit the target and select a channel", target.Name)
	}

	err := n.channelMgr.SendCronNotification(ctx, target.ChannelConfigID.String, target.PlatformChannelRef.String, "", message)
	if err != nil {
		logger.WithFields("target", target.Name, "channel_ref", target.PlatformChannelRef.String).WithError(err).
			Warn("alerts: failed to send channel notification — verify the bot has Send Messages permission in this channel")
		return err
	}
	return nil
}

func (n *NotificationRouter) sendViaWebhook(ctx context.Context, target *NotificationTargetRecord, message string) error {
	if !target.WebhookURL.Valid {
		return fmt.Errorf("webhook URL not set on target %s", target.ID)
	}

	payload, _ := json.Marshal(map[string]string{
		"text":    message,
		"message": message,
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.WebhookURL.String, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	// Apply custom headers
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
		logger.WithFields("target", target.Name).WithError(err).Warn("alerts: webhook delivery failed")
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)

	if resp.StatusCode >= 400 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	return nil
}

func formatFiringMessage(rule *AlertRuleRecord, metricValue float64) string {
	severityEmoji := "⚠️"
	if rule.Severity == "critical" {
		severityEmoji = "🚨"
	} else if rule.Severity == "info" {
		severityEmoji = "ℹ️"
	}

	return fmt.Sprintf(
		"%s *Alert Firing*: %s\nSeverity: %s | Category: %s\nMetric: %s %s %.2f (current: %.2f)\nWindow: %ds",
		severityEmoji, rule.Name,
		rule.Severity, rule.Category,
		rule.Metric, rule.Operator, rule.Threshold, metricValue,
		rule.DurationSeconds,
	)
}

// severityMeetsMin checks if the alert severity is at least as severe as the target's minimum.
func severityMeetsMin(alertSeverity, minSeverity string) bool {
	order := map[string]int{"critical": 3, "warning": 2, "info": 1}
	return order[alertSeverity] >= order[minSeverity]
}
