package alerts

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

func TestIssueSubjects(t *testing.T) {
	resolved := time.Date(2026, 12, 1, 9, 30, 15, 123456000, time.UTC)
	at := time.Date(2026, 12, 1, 9, 59, 0, 0, time.UTC)
	cases := map[string]string{
		IssueSubjectNew("a1b2"):                 "a1b2",
		IssueSubjectRegressed("a1b2", resolved): "a1b2",
		IssueSubjectSpike("a1b2", at):           "a1b2",
		EvalRunSubject("run-1"):                 "",
		"":                                      "",
		"spike:nohour":                          "",
	}
	for subject, want := range cases {
		if got := IssueFingerprintFromSubject(subject); got != want {
			t.Fatalf("%q -> %q, want %q", subject, got, want)
		}
	}
	// One regression episode per resolution; one spike key per hour.
	if IssueSubjectRegressed("a", resolved) == IssueSubjectRegressed("a", resolved.Add(time.Microsecond)) {
		t.Fatal("two resolutions share a regression key")
	}
	if IssueSubjectSpike("a", at) != IssueSubjectSpike("a", at.Add(-59*time.Minute)) {
		t.Fatal("the same hour gave two spike keys")
	}
	if IssueSubjectSpike("a", at) == IssueSubjectSpike("a", at.Add(time.Minute)) {
		t.Fatal("the next hour reused the spike key")
	}
}

// The details variant carries what happened, the issue, its facts and the
// link, keeps chat markdown from interpreting the title, and sends the same
// facts to webhooks as a structured object.
func TestNotifyDetails(t *testing.T) {
	rule := &AlertRuleRecord{ID: "r1", Name: "New issue", Severity: "warning", Category: "issues", Metric: IssueMetricNew}
	d := Details{
		Headline: "New issue",
		Subject:  "boom `@here` <!channel>\nsecond line",
		Fields:   []DetailField{{"Events", "3 in the last 17 minutes"}, {"Users", "2"}, {"Provider", "openai"}},
		Link:     "https://console.example.com/observability/issues/a1b2",
		Data:     map[string]any{"kind": IssueMetricNew, "fingerprint": "a1b2"},
	}
	msg := buildDetailsMessage(rule, d)
	body := msg.Embeds[0].Description
	if !strings.Contains(body, "`boom '@here' <!channel> second line`") {
		t.Fatalf("title not fenced as one code span: %q", body)
	}
	if strings.Contains(body, "New issue: New issue") || !strings.Contains(body, "*New issue*") {
		t.Fatalf("the headline repeats the rule name: %q", body)
	}
	if got := detailsTitle(&AlertRuleRecord{Name: "Payments pager"}, d); got != "Payments pager: New issue" {
		t.Fatalf("a renamed rule's title = %q", got)
	}
	for _, want := range []string{"*Events:* 3 in the last 17 minutes", "*Users:* 2", "<https://console.example.com/observability/issues/a1b2|Open in Everstack>"} {
		if !strings.Contains(body, want) {
			t.Fatalf("message lacks %q: %q", want, body)
		}
	}
	plain := formatDetailsPlaintext(rule, d)
	if strings.Contains(plain, "\n") || !strings.Contains(plain, "(events 3 in the last 17 minutes, users 2, provider openai)") {
		t.Fatalf("plaintext = %q", plain)
	}

	hook := newCountingHook(t)
	store := &targetsOnly{targets: []*NotificationTargetRecord{{
		ID: "t1", Name: "hook", TargetType: "webhook", MinSeverity: "info",
		WebhookURL: sql.NullString{String: hook.URL + "/hook", Valid: true},
	}}}
	n := NewNotificationRouter(store, nil, "")
	if got := n.NotifyDetails(context.Background(), rule, d); got != 1 {
		t.Fatalf("delivered = %d", got)
	}
	hook.mu.Lock()
	defer hook.mu.Unlock()
	details, _ := hook.bodies[0]["details"].(map[string]any)
	if details["fingerprint"] != "a1b2" || hook.bodies[0]["text"] != plain {
		t.Fatalf("webhook body = %v", hook.bodies[0])
	}
}

type targetsOnly struct {
	AlertStore
	targets []*NotificationTargetRecord
}

func (s *targetsOnly) GetTargetsForRule(context.Context, string, string) ([]*NotificationTargetRecord, error) {
	return s.targets, nil
}
