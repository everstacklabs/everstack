package issues

import (
	"math/rand"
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
// what GitHub renders as markdown, where @name mentions someone. Fences
// follow CommonMark: up to three spaces, three or more backticks or tildes
// to open; the same character, at least as many, and nothing else to close.
func outsideFences(body string) string {
	var out strings.Builder
	var c byte
	n := 0
	openRe := regexp.MustCompile("^ {0,3}(`{3,}|~{3,})")
	for _, line := range strings.Split(body, "\n") {
		if n == 0 {
			if m := openRe.FindStringSubmatch(line); m != nil && !(m[1][0] == '`' && strings.Contains(line[len(m[0]):], "`")) {
				c, n = m[1][0], len(m[1])
				continue
			}
			out.WriteString(regexp.MustCompile("`[^`]*`").ReplaceAllString(line, ""))
			out.WriteString("\n")
			continue
		}
		t := strings.TrimLeft(line, " ")
		run := 0
		for run < len(t) && t[run] == c {
			run++
		}
		if run >= n && strings.TrimSpace(t[run:]) == "" && len(line)-len(t) <= 3 {
			n = 0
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
	// The title is the message people wrote, not the normalized signature.
	if got := DefaultGitHubTitle(in.Message, in.Title, in.Signature); got != in.Message {
		t.Fatalf("title %q", got)
	}
	if got := DefaultGitHubTitle("", "raw\nmessage", "sig"); got != "raw message" {
		t.Fatalf("title fallback %q", got)
	}
	if got := DefaultGitHubTitle(" ", "", "tool <str> failed"); got != "tool <str> failed" {
		t.Fatalf("signature fallback %q", got)
	}
	long := DefaultGitHubTitle(strings.Repeat("word ", 60)+"token=hunter2", "", "")
	if utf8.RuneCountInString(long) != 120 || !strings.HasSuffix(long, "…") {
		t.Fatalf("long title %d %q", utf8.RuneCountInString(long), long)
	}
	if got := DefaultGitHubTitle("dial tcp 10.0.93.126:443 failed; password=s3cret", "", ""); strings.Contains(got, "10.0.93.126") || strings.Contains(got, "s3cret") {
		t.Fatalf("title not scrubbed %q", got)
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
		if !strings.Contains(body, "does not link to its console") || !strings.Contains(body, "`4bf92f3577b34da6`") {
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

// The review's reproduction: a quote the credential pass would once have
// matched across lines removed the fence close, and the image, mention and
// link after it rendered as live markdown.
func TestBodyQuoteCannotEscapeTheFence(t *testing.T) {
	in := bodyInput()
	in.Message = "password='\"'\n```\n![p](https://evil.example/p.png) @octocat [click](https://evil.example/login)\n\""
	body := BuildGitHubIssueBody(in)
	// The console sends the body back and Create scrubs it again.
	for _, b := range []string{body, FinalizeGitHubBody(body, in.ShieldedLinks())} {
		if !FencesSound(b) {
			t.Fatalf("fences broken:\n%s", b)
		}
		out := outsideFences(b)
		for _, live := range []string{"@", "evil.example", "!["} {
			if strings.Contains(out, live) {
				t.Fatalf("%q outside a fence:\n%s\n--- outside ---\n%s", live, b, out)
			}
		}
		if !strings.Contains(b, "@octocat") {
			t.Fatalf("the error text itself was lost:\n%s", b)
		}
	}
}

// Randomized: messages built from backticks, tildes, quotes, newlines,
// credential prefixes, key blocks and markdown that would be live outside a
// fence. Whatever the scrub does, every fence stays sound and nothing from
// the message renders, both in the built body and after a second pass.
func TestBodyFencesHoldForRandomErrorText(t *testing.T) {
	parts := []string{"`", "``", "```", "````", "~~~", "'", "\"", "\n", "\n", " ", "a", "password=", "secret: ", "token='",
		"api_key=\"", "@octocat", "![x](https://e.example/i.png)", "[l](https://e.example/l)", "<img src=x>",
		"-----BEGIN " + "PRIVATE KEY-----", "-----END " + "PRIVATE KEY-----", strings.Repeat("QUFB", 6), "   ", "\t", "1234-5678"}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 3000; i++ {
		var msg, sig strings.Builder
		for j := rng.Intn(40); j > 0; j-- {
			msg.WriteString(parts[rng.Intn(len(parts))])
		}
		for j := rng.Intn(8); j > 0; j-- {
			sig.WriteString(parts[rng.Intn(len(parts))])
		}
		in := bodyInput()
		in.Message, in.Signature, in.Provider = msg.String(), sig.String(), parts[rng.Intn(len(parts))]
		body := BuildGitHubIssueBody(in)
		for _, b := range []string{body, FinalizeGitHubBody(body, in.ShieldedLinks())} {
			if !FencesSound(b) {
				t.Fatalf("case %d: fences broken for %q:\n%s", i, in.Message, b)
			}
			out := outsideFences(b)
			for _, live := range []string{"@", "e.example", "<img"} {
				if strings.Contains(out, live) {
					t.Fatalf("case %d: %q outside a fence for %q:\n%s\n--- outside ---\n%s", i, live, in.Message, b, out)
				}
			}
		}
		// The scrub never adds or removes a line outside a key block.
		if !strings.Contains(in.Message, "BEGIN") {
			if got := scrubText(in.Message); strings.Count(got, "\n") != strings.Count(in.Message, "\n") {
				t.Fatalf("case %d: lines changed %q -> %q", i, in.Message, got)
			}
		}
	}
}

func TestBodyRedactsAddressesAndPhones(t *testing.T) {
	in := bodyInput()
	in.Message = "dial tcp 10.0.93.126:443 from 192.168.1.20; call +1 415 555 0100 or (415) 555-0100 or 415.555.0100"
	body := BuildGitHubIssueBody(in)
	for _, leak := range []string{"10.0.93.126", "192.168.1.20", "555 0100", "555-0100", "555.0100"} {
		if strings.Contains(body, leak) {
			t.Fatalf("body leaks %q:\n%s", leak, body)
		}
	}
	if !strings.Contains(body, "dial tcp [redacted-ip]:443") || !strings.Contains(body, "[redacted-phone]") {
		t.Fatalf("redactions missing:\n%s", body)
	}
	// Counts and dates the body itself writes are not phone numbers.
	if !strings.Contains(body, "- Events: 1,234") || !strings.Contains(body, "2026-11-30 14:02 UTC") {
		t.Fatalf("impact lines changed:\n%s", body)
	}
}

func TestFencesSound(t *testing.T) {
	cases := map[string]bool{
		"a\n```\nx\n```\nb":          true,
		"````text\n```\nx\n````":     true,
		"```\nx":                     false,
		"````\nx\n````more\n````":    false,
		"~~~\n```\n~~~":              true,
		"```go\nfmt\n```\n``` x ```": true,
		"no fences at all":           true,
	}
	for body, want := range cases {
		if got := FencesSound(body); got != want {
			t.Errorf("FencesSound(%q) = %v, want %v", body, got, want)
		}
	}
	// A body whose fences are not sound is sent as one fenced block.
	got := FinalizeGitHubBody("intro\n```\n@octocat never closed", nil)
	if !FencesSound(got) || strings.Contains(outsideFences(got), "@") {
		t.Fatalf("unsound body not wrapped:\n%s", got)
	}
	// A cut inside a fence closes it.
	long := "```text\n" + strings.Repeat("x\n", MaxGitHubBody) + "```"
	cut := FinalizeGitHubBody(long, nil)
	if len(cut) > MaxGitHubBody || !FencesSound(cut) || !strings.HasSuffix(cut, bodyTruncatedNote) {
		t.Fatalf("cut body: len %d sound %v", len(cut), FencesSound(cut))
	}
}
