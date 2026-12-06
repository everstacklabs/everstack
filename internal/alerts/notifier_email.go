package alerts

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/internal/email"
	"github.com/everstacklabs/everstack/internal/enterprise"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

var errEmailNotConfigured = errors.New("Email delivery is not configured on this server")
var errNoEmailRecipients = errors.New("No email addresses are configured for this target")

func emailDeliverySkipped(err error) bool {
	return errors.Is(err, errEmailNotConfigured) || errors.Is(err, errDailyEmailLimit) || errors.Is(err, errEmailAlreadyRefused)
}

func (n *NotificationRouter) ruleEffective(ctx context.Context, rule *AlertRuleRecord) bool {
	ok, err := RuleEffective(ctx, n.store, rule)
	if err != nil {
		logger.WithError(err).Warn("alerts: entitlement lookup failed; skipping notification")
	}
	return err == nil && ok
}

func (n *NotificationRouter) sendEmail(ctx context.Context, target *NotificationTargetRecord, rule *AlertRuleRecord, variant string, d Details) error {
	if n.emailSender == nil {
		if variant != "test" {
			n.emailWarning.Do(func() { logger.Warn("alerts: email delivery is not configured on this server") })
		}
		return errEmailNotConfigured
	}
	recipients := countRecipients(target.EmailAddresses)
	if recipients == 0 {
		return errNoEmailRecipients
	}
	quota, ok := n.store.(emailQuotaStore)
	if !ok {
		return errEmailQuotaUnavailable
	}
	test := variant == "test"
	if err := quota.reserveEmail(ctx, rule.TenantID, d.EventID, target.ID, recipients, test); err != nil {
		switch err {
		case errDailyEmailLimit:
			ruleID := rule.ID
			if test {
				ruleID = ""
			}
			logger.WithFields("tenant_id", rule.TenantID, "rule_id", ruleID, "target_id", target.ID).Warn(err.Error())
			return err
		case errEmailAlreadyRefused, ErrTestEmailLimit:
			return err
		default:
			return errEmailQuotaUnavailable
		}
	}
	fields := make([]email.AlertField, 0, len(d.Fields))
	for _, f := range d.Fields {
		fields = append(fields, email.AlertField{Name: f.Name, Value: f.Value})
	}
	link := d.Link
	if link == "" && n.dashboardURL != "" && !enterprise.ManagedGateway() {
		link = n.dashboardURL + "/observability/alerts"
	}
	subject := d.Subject
	if d.Data["kind"] == "eval_regression" {
		subject = "Evaluation scores fell below the baseline."
	}
	// Include the event facts for details so distinct issues or regressions in
	// the same bucket do not collide. Each recipient has its own provider key.
	// Keep the original firing email keys across gateway versions.
	if variant == "firing" {
		d.EventID = ""
	}
	event, _ := json.Marshal(d)
	sent := false
	var sendErr error
	for _, address := range target.EmailAddresses {
		address = strings.TrimSpace(address)
		if address == "" {
			continue
		}
		key := fmt.Sprintf("alert/%s/%s/%s/%d/%x", rule.ID, target.ID, variant, time.Now().Unix()/60,
			sha256.Sum256(append(append([]byte(address), '\n'), event...)))
		err := n.emailSender.SendAlert(ctx, email.AlertParams{
			To: address, IdempotencyKey: key, Variant: variant, AlertName: rule.Name,
			Severity: rule.Severity, Headline: d.Headline, Subject: subject, ConsoleURL: link, Fields: fields,
		})
		if err != nil {
			sendErr = errors.Join(sendErr, err)
		} else {
			sent = true
		}
	}
	if sendErr != nil {
		if sent {
			// Some recipients got it. Returning an error would make the caller
			// retry the whole target and email the successful recipients again
			// under a new minute bucket, so log the partial failure instead.
			logger.WithError(sendErr).Warnf("alerts: email delivery failed for some recipients of target %s", target.ID)
			return nil
		}
		return sendErr
	}
	return nil
}
