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
