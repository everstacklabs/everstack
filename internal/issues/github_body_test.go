package issues

import (
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func bodyInput() GitHubBodyInput {
	return GitHubBodyInput{
		Fingerprint: "a1b2c3d4e5f60718",
		Signature:   "Rate limit reached for gpt-5.5 in organization org-<id>",
		Title:       "Rate limit reached for gpt-5.5 in organization org-9f2",
		Category:    "rate_limit",
		Provider:    "openai",
		Model:       "gpt-5.5",
		Message:     "Rate limit reached for gpt-5.5 in organization org-9f2: Limit 30000",
		Events24h:   1234,
		Users24h:    56,
		FirstSeen:   time.Date(2026, 11, 30, 14, 2, 0, 0, time.UTC),
		LastSeen:    time.Date(2026, 12, 1, 9, 41, 0, 0, time.UTC),
		SampleTraceIDs: []string{
			"4bf92f3577b34da6a3ce929d0e0e4736", "not-hex!", "00f067aa0ba902b7", "1", "a", "b0", "c1c1c1c1c1",
			"d2d2d2d2d2", "e3e3e3e3e3",
		},
		ConsoleURL: "https://console.acme.dev",
	}
}

// outsideFences is the body with fenced blocks and inline code removed:
// what GitHub renders as markdown, where @name mentions someone.
func outsideFences(body string) string {
	var out strings.Builder
	in := ""
	for _, line := range strings.Split(body, "\n") {
		trim := strings.TrimSpace(line)
		if in == "" {
			if m := regexp.MustCompile("^(`{3,})").FindString(trim); m != "" {
				in = m
				continue
			}
			out.WriteString(regexp.MustCompile("`[^`]*`").ReplaceAllString(line, ""))
			out.WriteString("\n")
			continue
		}
		if strings.HasPrefix(trim, in) && strings.Trim(trim, "`") == "" {
			in = ""
		}
	}
	return out.String()
}

func TestBodyCarriesTheIssue(t *testing.T) {
	in := bodyInput()
	body := BuildGitHubIssueBody(in)
	for _, want := range []string{
		"Signature: Rate limit reached for gpt-5.5 in organization org-<id>",
		"Category:  Rate limit", "Provider:  openai", "Model:     gpt-5.5",
		"- Events: 1,234", "- Users: 56",
		"- First seen: 2026-11-30 14:02 UTC", "- Last seen: 2026-12-01 09:41 UTC",
		"Limit 30000",
		"[Open in Everstack](https://console.acme.dev/observability/issues/a1b2c3d4e5f60718)",
		"https://console.acme.dev/observability/traces?live=false&range=30d&trace=4bf92f3577b34da6a3ce929d0e0e4736",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body lacks %q:\n%s", want, body)
		}
	}
	if n := strings.Count(body, "/observability/traces?"); n != 5 {
		t.Fatalf("want 5 trace links, got %d", n)
	}
	if strings.Contains(body, "not-hex") {
		t.Fatal("a non-hex trace id was linked")
	}
	if got := DefaultGitHubTitle(in.Signature, in.Title); got != in.Signature {
		t.Fatalf("title %q", got)
	}
	if got := DefaultGitHubTitle("", "raw\nmessage"); got != "raw message" {
		t.Fatalf("fallback title %q", got)
	}
}

func TestBodyScrubsSecretsAndPII(t *testing.T) {
	in := bodyInput()
	// Built at run time so the repository's secret scan does not flag the
	// fixtures.
	awsKey := "AKIA" + "ABCDEFGHIJKLMNOP"
	in.Message = "connect postgres://app:hunter2@db.internal:5432/prod failed; api_key=sk-proj-abcdefghijklmnopqrstuvwx " +
		"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig user jane@example.com card " + "4111 1111 " + "1111 1111 " + awsKey
	in.Signature = "password=swordfish at /v1/chat"
	in.Provider = "openai token=abc123def"
	body := BuildGitHubIssueBody(in)
	for _, leak := range []string{"hunter2", "sk-proj-abcdefghijklmnopqrstuvwx", "eyJhbGciOiJIUzI1NiJ9", "jane@example.com",
		"4111 1111 " + "1111 1111", awsKey, "swordfish", "abc123def"} {
		if strings.Contains(body, leak) {
			t.Fatalf("body leaks %q:\n%s", leak, body)
		}
	}
	if !strings.Contains(body, "postgres://app:[redacted]@db.internal") {
		t.Fatalf("connection string not kept recognizable:\n%s", body)
	}
	// Titles are scrubbed too.
	if got := NormalizeGitHubTitle("auth failed for token=supersecret"); strings.Contains(got, "supersecret") {
		t.Fatalf("title %q", got)
	}
}

func TestBodyFencesErrorTextAgainstMentions(t *testing.T) {
	in := bodyInput()
	in.Message = "Cannot find module '@acme/sdk' (cc @octocat)\n```\n@team please look\n```\n<img src=x onerror=alert(1)> [click](https://evil.com)"
	in.Signature = "@scope/pkg failed ``` @alice"
	in.Provider = "@provider-team"
	in.Model = "@model"
	body := BuildGitHubIssueBody(in)
	t.Logf("body:\n%s", body)
	outside := outsideFences(body)
	if strings.Contains(outside, "@") {
		t.Fatalf("an @ outside a fence:\n%s\n--- outside ---\n%s", body, outside)
	}
	if strings.Contains(outside, "<img") || strings.Contains(outside, "evil.com") {
		t.Fatalf("markup outside a fence:\n%s", outside)
	}
	// The message's own ``` cannot close the fence: it is longer.
	if !strings.Contains(body, "````text\n") {
		t.Fatalf("fence not lengthened:\n%s", body)
	}
}

func TestBodyOmitsLinkBackWithoutAConsoleURL(t *testing.T) {
	for _, raw := range []string{"", "http://localhost:8089", "http://127.0.0.1:3000", "http://[::1]", "https://0.0.0.0",
		"http://app.localhost", "ftp://console.acme.dev", "https://user:p@console.acme.dev", "https://console.acme.dev/?x=1", "not a url"} {
		in := bodyInput()
		in.ConsoleURL = NormalizeConsoleURL(raw)
		if in.ConsoleURL != "" {
			t.Fatalf("%q kept as %q", raw, in.ConsoleURL)
		}
		body := BuildGitHubIssueBody(in)
		if strings.Contains(body, "Open in Everstack") || strings.Contains(body, "http://") || strings.Contains(body, "/observability/") {
			t.Fatalf("%q: link back emitted:\n%s", raw, body)
		}
		if !strings.Contains(body, "no public console URL set") || !strings.Contains(body, "`4bf92f3577b34da6`") {
			t.Fatalf("%q: body does not say so:\n%s", raw, body)
		}
	}
	if got := NormalizeConsoleURL("https://console.acme.dev/"); got != "https://console.acme.dev" {
		t.Fatalf("normalized %q", got)
	}
	if got := NormalizeConsoleURL("https://acme.dev/everstack/"); got != "https://acme.dev/everstack" {
		t.Fatalf("with a path %q", got)
	}
}

// A fingerprint or trace id can be all digits, which the PII pass reads as a
// card number. Server-built links survive scrubbing, in the default body and
// when an edited body is scrubbed again.
func TestBodyKeepsAllDigitLinks(t *testing.T) {
	in := bodyInput()
	in.Fingerprint = "1234567890123456"
	in.SampleTraceIDs = []string{"12345678901234567890123456789012"}
	body := BuildGitHubIssueBody(in)
	issue := "https://console.acme.dev/observability/issues/1234567890123456"
	trace := "https://console.acme.dev/observability/traces?live=false&range=30d&trace=12345678901234567890123456789012"
	if !strings.Contains(body, issue) || !strings.Contains(body, trace) {
		t.Fatalf("links broken:\n%s", body)
	}
	if !strings.Contains(body, "[`1234567890123456`]("+trace) {
		t.Fatalf("short id label broken:\n%s", body)
	}
	edited := body + "\nalso card 4242424242424242"
	again := FinalizeGitHubBody(edited, in.ShieldedLinks())
	if !strings.Contains(again, issue) || !strings.Contains(again, trace) || strings.Contains(again, "4242424242424242") {
		t.Fatalf("re-scrub:\n%s", again)
	}
	// Without a console URL the ids are shown as code; they survive too.
	in.ConsoleURL = ""
	plain := BuildGitHubIssueBody(in)
	if !strings.Contains(plain, "`1234567890123456`") || !strings.Contains(plain, "Everstack issue `1234567890123456`") || strings.Contains(plain, "REDACTED") {
		t.Fatalf("ids redacted without a console URL:\n%s", plain)
	}
}

func TestBodyTruncatesToGitHubLimit(t *testing.T) {
	huge := strings.Repeat("é", MaxGitHubBody) // 2 bytes each
	out := FinalizeGitHubBody(huge, nil)
	if len(out) > MaxGitHubBody || !utf8.ValidString(out) || !strings.HasSuffix(out, bodyTruncatedNote) {
		t.Fatalf("len %d valid %v", len(out), utf8.ValidString(out))
	}
	exact := strings.Repeat("a", MaxGitHubBody)
	if got := FinalizeGitHubBody(exact, nil); got != exact {
		t.Fatal("a body at the limit was cut")
	}
	in := bodyInput()
	in.Message = strings.Repeat("x", 100000)
	if body := BuildGitHubIssueBody(in); len(body) > MaxGitHubBody || !strings.Contains(body, "[... truncated ...]") {
		t.Fatalf("default body len %d", len(body))
	}
	if got := NormalizeGitHubTitle(strings.Repeat("t", 400)); utf8.RuneCountInString(got) != MaxGitHubTitle {
		t.Fatalf("title runes %d", utf8.RuneCountInString(got))
	}
	if got := FinalizeGitHubBody("a\x00b\r\nc\xff", nil); got != "ab\nc" {
		t.Fatalf("control cleanup %q", got)
	}
}
