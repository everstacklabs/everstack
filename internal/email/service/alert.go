package service

import (
	"context"
	"net/url"
	"regexp"
	"strings"
)

// AlertParams holds customer-facing facts only. Provider deduplication keys
// are transport metadata and never enter the template data.
type AlertParams struct {
	To, IdempotencyKey                                 string
	Variant                                            string // firing, resolved, details, test
	AlertName, Severity, Headline, Subject, ConsoleURL string
	Fields                                             []AlertField
}

type AlertField struct{ Name, Value string }

var alertUUID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func alertText(s string) string {
	s = alertUUID.ReplaceAllString(s, "[reference omitted]")
	return strings.Join(strings.Fields(s), " ")
}

func alertData(p AlertParams) map[string]interface{} {
	headline := p.Headline
	switch p.Variant {
	case "firing":
		headline = "Alert triggered"
	case "resolved":
		headline = "Alert recovered"
	case "test":
		headline = "Test notification"
	}
	if headline == "" {
		headline = "Alert notification"
	}
	severity := "Information"
	switch strings.ToLower(p.Severity) {
	case "critical":
		severity = "Critical"
	case "warning":
		severity = "Warning"
	}
	fields := make([]AlertField, 0, len(p.Fields))
	for _, f := range p.Fields {
		name := strings.ToLower(strings.TrimSpace(f.Name))
		// IDs, tier codes and machine states belong in the console, not mail.
		if name == "id" || strings.HasSuffix(name, " id") || strings.HasSuffix(name, "_id") || strings.Contains(name, "status") || strings.Contains(name, "tier") {
			continue
		}
		fields = append(fields, AlertField{Name: alertText(f.Name), Value: alertText(f.Value)})
	}
	link := p.ConsoleURL
	// The template falls back to the configured console root when no scoped
	// link is available. Managed gateways do not know workspace URL slugs.
	if u, err := url.Parse(link); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		link = ""
	} else if alertUUID.MatchString(link) {
		link = u.Scheme + "://" + u.Host + "/observability/alerts"
	}
	// The subject is fixed per variant: rule, target and issue names are
	// tenant-controlled and stay in the body.
	subjectLine := "Everstack alert"
	switch p.Variant {
	case "firing":
		subjectLine = "Everstack alert triggered"
	case "resolved":
		subjectLine = "Everstack alert recovered"
	case "test":
		subjectLine = "Everstack alert test"
	}
	return map[string]interface{}{
		"subject_line": subjectLine,
		"alert_name":   alertText(p.AlertName), "severity": severity,
		"headline": alertText(headline), "subject": alertText(p.Subject),
		"fields": fields, "console_url": link,
		"test": p.Variant == "test",
	}
}

// SendAlert sends a firing, recovery, issue, regression or test notice.
func (s *EmailService) SendAlert(ctx context.Context, p AlertParams) error {
	_, err := s.SendEmail(ctx, SendEmailRequest{Type: EmailTypeAlert, To: p.To, IdempotencyKey: p.IdempotencyKey, Data: alertData(p)})
	return err
}
