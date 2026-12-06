package alerts

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/sirupsen/logrus"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/channels"
	"github.com/everstacklabs/everstack/internal/email"
)

type alertMailer struct {
	mu   sync.Mutex
	sent []email.AlertParams
	err  error
}

func (*policyStore) reserveEmail(context.Context, string, string, string, int, bool) error {
	return nil
}

func (m *alertMailer) SendAlert(_ context.Context, p email.AlertParams) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, p)
	return m.err
}

func TestAlertEmailPaths(t *testing.T) {
	for _, variant := range []string{"firing", "resolved", "details", "test"} {
		for _, outcome := range []string{"sent", "missing sender", "provider failure", "empty recipients"} {
			t.Run(variant+"/"+outcome, func(t *testing.T) {
				managedAlerts(t, false)
				rule := &AlertRuleRecord{ID: "rule", TenantID: "free", Name: "Production errors", Severity: "warning", Metric: "error_rate", Operator: ">", Threshold: 10, DurationSeconds: 60}
				target := &NotificationTargetRecord{ID: "target", TenantID: "free", TargetType: "email", Name: "Operations", EmailAddresses: []string{"", "  ", "a@example.com", " b@example.com "}, MinSeverity: "info"}
				if outcome == "empty recipients" {
					target.EmailAddresses = []string{"", " "}
				}
				store := &policyStore{targets: []*NotificationTargetRecord{target}}
				router := NewNotificationRouter(store, nil, "https://console.example.com")
				mail := &alertMailer{}
				if outcome == "provider failure" {
					mail.err = errors.New("provider rejected")
				}
				if outcome != "missing sender" {
					router.SetEmailSender(mail)
				}
				ctx := context.Background()
				var err error
				delivered := 0
				switch variant {
				case "firing":
					delivered = router.NotifyFiring(ctx, rule, 42)
				case "resolved":
					router.NotifyResolved(ctx, rule)
				case "details":
					delivered = router.NotifyDetails(ctx, rule, Details{Headline: "New issue", Subject: "Requests failed", Fields: []DetailField{{Name: "Events", Value: "42"}}, Link: "https://console.example.com/observability/issues"})
				case "test":
					err = router.SendTestNotification(ctx, target)
				}
				if variant == "test" {
					if (err == nil) != (outcome == "sent") {
						t.Fatalf("test error=%v", err)
					}
					if outcome == "missing sender" && err.Error() != "Email delivery is not configured on this server" {
						t.Fatal(err)
					}
				}
				if variant == "details" || variant == "firing" {
					want := 0
					if outcome == "sent" {
						want = 1
					}
					if delivered != want {
						t.Fatalf("delivered=%d want=%d", delivered, want)
					}
				}
				wantSends := 2
				if outcome == "missing sender" || outcome == "empty recipients" {
					wantSends = 0
				}
				if len(mail.sent) != wantSends {
					t.Fatalf("sends=%d want=%d", len(mail.sent), wantSends)
				}
				for _, p := range mail.sent {
					if p.Variant != variant || p.ConsoleURL == "" || p.To != strings.TrimSpace(p.To) || !strings.Contains(p.IdempotencyKey, "/"+variant+"/") {
						t.Fatalf("params=%+v", p)
					}
					if variant != "test" && (p.AlertName != rule.Name || p.Severity != "warning") {
						t.Fatalf("params=%+v", p)
					}
					if variant == "details" && (p.Headline != "New issue" || len(p.Fields) != 1) {
						t.Fatalf("details=%+v", p)
					}
				}
				if len(mail.sent) == 2 && mail.sent[0].IdempotencyKey == mail.sent[1].IdempotencyKey {
					t.Fatal("recipient keys collided")
				}
			})
		}
	}
}

func TestAlertDeliveryTargetPolicy(t *testing.T) {
	for _, tc := range []struct {
		tenant           string
		managed, allowed bool
	}{
		{"free", true, false}, {"basic", true, true}, {"exempt", true, true}, {"free", false, true},
	} {
		t.Run(tc.tenant+"/"+map[bool]string{true: "cloud", false: "local"}[tc.managed], func(t *testing.T) {
			managedAlerts(t, tc.managed)
			for _, typ := range []string{"channel", "webhook"} {
				rule := &AlertRuleRecord{ID: "rule", TenantID: tc.tenant, Name: "Errors", Severity: "warning", Enabled: true}
				target := &NotificationTargetRecord{ID: "channel", TenantID: tc.tenant, TargetType: typ, WebhookURL: sql.NullString{String: "https://hooks.example.com", Valid: true}, MinSeverity: "info"}
				channel := &countingChannel{}
				// Set the channel routing fields so an allowed send reaches the fake.
				target.ChannelConfigID.String, target.ChannelConfigID.Valid = "config", true
				target.PlatformChannelRef.String, target.PlatformChannelRef.Valid = "room", true
				store := &policyStore{rules: []*AlertRuleRecord{rule}, targets: []*NotificationTargetRecord{target}}
				router := NewNotificationRouter(store, channel, "")
				router.httpClient = &http.Client{Transport: policyTransport(func(*http.Request) (*http.Response, error) {
					channel.calls++
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok"))}, nil
				})}
				ctx := context.Background()
				router.NotifyFiring(ctx, rule, 42)
				router.NotifyResolved(ctx, rule)
				router.NotifyDetails(ctx, rule, Details{Headline: "New issue"})
				err := router.SendTestNotification(ctx, target)
				want := 0
				if tc.allowed {
					want = 4
				}
				if channel.calls != want || (err == nil) != tc.allowed {
					t.Fatalf("%s sends=%d err=%v", typ, channel.calls, err)
				}
			}
		})
	}
}

func TestEmailDetailsDoNotCollideWithinBucket(t *testing.T) {
	managedAlerts(t, false)
	mail := &alertMailer{}
	router := NewNotificationRouter(&policyStore{}, nil, "")
	router.SetEmailSender(mail)
	target := &NotificationTargetRecord{ID: "target", EmailAddresses: []string{"a@example.com"}}
	rule := &AlertRuleRecord{ID: "rule"}
	// Keep the test independent of a wall-clock bucket boundary.
	for i := 0; i < 3; i++ {
		mail.sent = nil
		before := time.Now().Unix() / 60
		for _, subject := range []string{"first issue", "second issue", "first issue"} {
			if err := router.sendEmail(context.Background(), target, rule, "details", Details{Subject: subject}); err != nil {
				t.Fatal(err)
			}
		}
		if before != time.Now().Unix()/60 {
			continue
		}
		if mail.sent[0].IdempotencyKey == mail.sent[1].IdempotencyKey || mail.sent[0].IdempotencyKey != mail.sent[2].IdempotencyKey {
			t.Fatal("event deduplication keys are incorrect")
		}
		return
	}
	t.Fatal("could not observe one time bucket")
}

type countingChannel struct{ calls int }

func (c *countingChannel) SendRichNotificationForTenant(context.Context, string, string, string, channels.OutboundMessage) error {
	c.calls++
	return nil
}

func TestMissingEmailSenderWarnsOnce(t *testing.T) {
	managedAlerts(t, false)
	var logs bytes.Buffer
	previous := logrus.StandardLogger().Out
	logger.SetOutput(&logs)
	t.Cleanup(func() { logger.SetOutput(previous) })
	rule := &AlertRuleRecord{ID: "rule", Severity: "warning"}
	store := &policyStore{targets: []*NotificationTargetRecord{{TargetType: "email", EmailAddresses: []string{"ops@example.com"}, MinSeverity: "info"}}}
	router := NewNotificationRouter(store, nil, "")
	ctx := context.Background()
	router.NotifyFiring(ctx, rule, 1)
	router.NotifyResolved(ctx, rule)
	router.NotifyDetails(ctx, rule, Details{Headline: "New issue"})
	if count := strings.Count(logs.String(), "email delivery is not configured"); count != 1 {
		t.Fatalf("warnings=%d logs=%s", count, logs.String())
	}
}

type policyTransport func(*http.Request) (*http.Response, error)

func (f policyTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRegressionEmailUsesCustomerWords(t *testing.T) {
	managedAlerts(t, false)
	const id = "12345678-1234-1234-1234-123456789abc"
	mail := &alertMailer{}
	router := NewNotificationRouter(&policyStore{}, nil, "https://console.example.com")
	router.SetEmailSender(mail)
	err := router.sendEmail(context.Background(), &NotificationTargetRecord{EmailAddresses: []string{"ops@example.com"}},
		&AlertRuleRecord{Name: "Evaluation quality"}, "details", Details{Headline: "Eval scores regressed", Subject: "Run " + id,
			Data: map[string]any{"kind": "eval_regression", "run_id": id}})
	if err != nil {
		t.Fatal(err)
	}
	if len(mail.sent) != 1 || strings.Contains(mail.sent[0].Subject, id) || mail.sent[0].Subject != "Evaluation scores fell below the baseline." {
		t.Fatalf("sent=%+v", mail.sent)
	}
}
