package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/everstacklabs/everstack/internal/email/config"
	"github.com/everstacklabs/everstack/internal/email/resend"
	"github.com/everstacklabs/everstack/internal/email/types"
)

func TestAlertEmailVariants(t *testing.T) {
	for _, tc := range []struct{ variant, headline, subject string }{
		{"firing", "Alert triggered", "Everstack alert triggered"}, {"resolved", "Alert recovered", "Everstack alert recovered"},
		{"details", "New issue", "Everstack alert"}, {"test", "Test notification", "Everstack alert test"},
	} {
		t.Run(tc.variant, func(t *testing.T) {
			p := AlertParams{Variant: tc.variant, AlertName: "Production errors", Severity: "critical", Headline: "New issue", Subject: "The request failed.", ConsoleURL: "https://console.example.com/observability/alerts", Fields: []AlertField{{Name: "Events", Value: "42"}}}
			preview, err := RenderPreview(config.DefaultConfig(), Preview{Type: types.EmailTypeAlert, Data: alertData(p)})
			if err != nil {
				t.Fatal(err)
			}
			// Rule and issue names are tenant-controlled, so they never reach the subject.
			if preview.Subject != tc.subject {
				t.Fatal(preview.Subject)
			}
			for _, want := range []string{tc.headline, "Production errors", "Critical", "Events", "42", "The request failed.", p.ConsoleURL} {
				if !strings.Contains(preview.HTML, want) {
					t.Errorf("missing %q", want)
				}
			}
			if preview.From != config.DefaultConfig().Senders.Alerts.FromAddress() {
				t.Fatal(preview.From)
			}
		})
	}
}

func TestAlertEmailCustomerCopy(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	p := AlertParams{Variant: "details", AlertName: "Errors <script>oops</script>", Severity: "info", Headline: "Eval scores regressed", Subject: "Run " + id + " against baseline " + id, ConsoleURL: "https://console.example.com/observability/alerts?rule=" + id,
		Fields: []AlertField{{Name: "Status", Value: "firing"}, {Name: "Tier", Value: "basic"}, {Name: "Run ID", Value: id}, {Name: "Score", Value: "Accuracy < 0.8 " + id}}}
	preview, err := RenderPreview(config.DefaultConfig(), Preview{Type: types.EmailTypeAlert, Data: alertData(p)})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{id, "firing", "basic"} {
		if strings.Contains(preview.HTML, bad) || strings.Contains(preview.Subject, bad) {
			t.Errorf("internal or unsafe content %q", bad)
		}
	}
	if strings.Contains(preview.HTML, "<script>") {
		t.Fatal("alert name rendered as HTML")
	}
	if !strings.Contains(preview.HTML, "Information") || !strings.Contains(preview.HTML, "Accuracy &lt; 0.8") {
		t.Fatal("missing readable severity or escaped score")
	}
}

type alertTransport func(*http.Request) (*http.Response, error)

func (f alertTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendAlertMatchesPreviewAndForwardsKey(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Resend.APIKey = "test-key"
	p := AlertParams{To: "ops@example.com", IdempotencyKey: "alert/rule/firing/123", Variant: "firing", AlertName: "Errors", Severity: "warning"}
	preview, err := RenderPreview(cfg, Preview{Type: types.EmailTypeAlert, Data: alertData(p)})
	if err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	sends := 0
	http.DefaultTransport = alertTransport(func(r *http.Request) (*http.Response, error) {
		sends++
		var sent resend.SendEmailParams
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		if sent.Subject != preview.Subject || sent.HTML != preview.HTML || sent.From != preview.From || sent.To[0] != p.To || r.Header.Get("Idempotency-Key") != p.IdempotencyKey {
			t.Fatalf("provider payload=%+v", sent)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"provider-1"}`)), Header: make(http.Header)}, nil
	})
	if err := NewEmailService(cfg).SendAlert(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if sends != 1 {
		t.Fatalf("sends=%d", sends)
	}
}

func TestAlertEmailFallsBackToConfiguredConsole(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.CloudURL = "https://console.example.com"
	for _, link := range []string{"", "javascript:alert(1)"} {
		preview, err := RenderPreview(cfg, Preview{Type: types.EmailTypeAlert, Data: alertData(AlertParams{Variant: "test", ConsoleURL: link})})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(preview.HTML, `href="https://console.example.com"`) || strings.Contains(preview.HTML, "javascript:") {
			t.Fatal("missing safe console link")
		}
	}
}
