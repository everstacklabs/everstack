package issues

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/everstacklabs/everstack/internal/lib/secretlog"
	"github.com/everstacklabs/everstack/internal/redact"
)

// GitHub's limits: an issue title is at most 256 characters and a body at
// most 65,536. The body is capped in bytes, which also keeps it under the
// limit however GitHub counts characters.
const (
	MaxGitHubTitle = 256
	MaxGitHubBody  = 65536

	// maxBodyMessage and maxBodySignature cap the error text the default
	// body quotes.
	maxBodyMessage   = 8000
	maxBodySignature = 1000
	maxBodyTraces    = 5
)

// NormalizeConsoleURL returns the console's public base URL as links can
// use it, or "" when it is not one a reader outside the gateway's host can
// open: not http(s), no host, userinfo, a query or fragment, or a loopback,
// unspecified or localhost host. An unknown URL leaves the link back out;
// a broken one would be worse.
func NormalizeConsoleURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return ""
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return u.String()
}

// GitHubBodyInput is what the default body says about an issue.
type GitHubBodyInput struct {
	Fingerprint string
	Signature   string
	Title       string
	Category    string
	Provider    string
	Model       string
	// Message is the latest event's error message (raw; scrubbed here).
	Message   string
	Events24h int64
	Users24h  int64
	FirstSeen time.Time
	LastSeen  time.Time
	// SampleTraceIDs: up to five are linked; non-hex ids are dropped.
	SampleTraceIDs []string
	// ConsoleURL is the normalized console base URL, or "".
	ConsoleURL string
}

var hexIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8,64}$`)

// consoleLinks are the server-built URLs a body for this issue may carry:
// the issue itself and its sample traces.
func (in GitHubBodyInput) consoleLinks() (issue string, traces []string, ids []string) {
	if in.ConsoleURL == "" || !ValidFingerprint(in.Fingerprint) {
		return "", nil, sampleIDs(in.SampleTraceIDs)
	}
	issue = in.ConsoleURL + "/observability/issues/" + in.Fingerprint
	ids = sampleIDs(in.SampleTraceIDs)
	for _, id := range ids {
		traces = append(traces, in.ConsoleURL+"/observability/traces?live=false&range=30d&trace="+id)
	}
	return issue, traces, ids
}

func sampleIDs(in []string) []string {
	out := make([]string, 0, maxBodyTraces)
	for _, id := range in {
		if len(out) == maxBodyTraces {
			break
		}
		if hexIDRe.MatchString(id) {
			out = append(out, strings.ToLower(id))
		}
	}
	return out
}

// ShieldedLinks are the server's own strings FinalizeGitHubBody keeps
// intact for this issue: its console links, the fingerprint and the trace
// ids (full and as shown). Any of them can be all digits, which the PII pass
// would read as a card number.
func (in GitHubBodyInput) ShieldedLinks() []string {
	issue, traces, ids := in.consoleLinks()
	out := append([]string{}, traces...)
	if issue != "" {
		out = append(out, issue)
	}
	if ValidFingerprint(in.Fingerprint) {
		out = append(out, in.Fingerprint)
	}
	for _, id := range ids {
		out = append(out, id, shortTraceID(id))
	}
	return out
}

// shortTraceID is how the body shows a trace id: its first 16 characters.
func shortTraceID(id string) string {
	if len(id) > 16 {
		return id[:16]
	}
	return id
}

// scrubText removes credentials (secretlog) and personal data (emails,
// SSNs, card numbers: internal/redact) from text bound for GitHub.
//
// Every pass is line-local: ScrubCredentials works line by line (tracking
// only private key blocks across lines) and the others run on each line, so
// no line break, and no fence line, is ever removed.
func scrubText(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = urlSecretParam.ReplaceAllString(s, "${1}[redacted]")
	lines := strings.Split(secretlog.ScrubCredentials(s), "\n")
	for i, line := range lines {
		line = redact.Redact(line).Text
		// Only for text bound for GitHub: on screen in the console these
		// would be noise (stack traces are full of addresses and versions).
		line = ipv4Re.ReplaceAllString(line, "[redacted-ip]")
		lines[i] = phoneRe.ReplaceAllString(line, "[redacted-phone]")
	}
	return strings.Join(lines, "\n")
}

var (
	// Query names are case insensitive; preserve names and non-secret SAS
	// fields such as se (expiry). Scrub before other passes can split a value.
	urlSecretParam = regexp.MustCompile(`(?i)([?&](?:sig|signature|x-amz-signature|x-amz-credential|x-amz-security-token|x-goog-signature|x-goog-credential|token|access_token|refresh_token|id_token|api_key|apikey|key|code|client_secret|password)=)[^&#\s"'<>\x60]*`)
	ipv4Re         = regexp.MustCompile(`\b(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:\.(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}\b`)
	// Phone numbers with separators: +1 415 555 0100, (415) 555-0100,
	// 415.555.0100. Bare digit runs are left to the card-number pass.
	phoneRe = regexp.MustCompile(`(?:\+\d{1,3}[ .-]?)?(?:\(\d{3}\)[ .-]?|\b\d{3}[ .-])\d{3}[ .-]\d{4}\b`)
)

// fenced wraps text in a code fence longer than any backtick run inside it,
// so the text cannot close the fence early. Inside a fence GitHub renders
// nothing: no @mentions, links or HTML.
func fenced(text string) string {
	longest, run := 0, 0
	for _, c := range text {
		if c == '`' {
			run++
			if run > longest {
				longest = run
			}
		} else {
			run = 0
		}
	}
	n := 3
	if longest >= n {
		n = longest + 1
	}
	f := strings.Repeat("`", n)
	return f + "text\n" + strings.TrimRight(text, "\n") + "\n" + f
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "\n[... truncated ...]"
}

func formatCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		return s
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func formatWhen(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

var categoryNames = map[string]string{
	"rate_limit": "Rate limit", "context_length": "Context length", "provider_5xx": "Provider error",
	"guardrail_block": "Guardrail block", "tool_error": "Tool error", "timeout": "Timeout",
	"auth": "Authentication", "parse_error": "Parse error", "other": "Other",
}

// singleLine collapses whitespace runs (line breaks included) to one space.
func singleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// maxDefaultTitle caps the default title; the user may lengthen it.
const maxDefaultTitle = 120

// DefaultGitHubTitle is the issue's error message as people wrote it, not
// the normalized signature (which reads as broken text in a tracker):
// scrubbed, on one line, at most 120 characters. The signature is the
// fallback when there is no message.
func DefaultGitHubTitle(message, title, signature string) string {
	for _, t := range []string{message, title, signature} {
		if v := singleLine(scrubText(t)); v != "" {
			if utf8.RuneCountInString(v) > maxDefaultTitle {
				v = strings.TrimSpace(string([]rune(v)[:maxDefaultTitle-1])) + "…"
			}
			return v
		}
	}
	return ""
}

// NormalizeGitHubTitle scrubs a title and fits it to GitHub: one line, at
// most 256 characters. Empty when nothing is left.
func NormalizeGitHubTitle(raw string) string {
	t := singleLine(scrubText(raw))
	if utf8.RuneCountInString(t) > MaxGitHubTitle {
		t = strings.TrimSpace(string([]rune(t)[:MaxGitHubTitle-1])) + "…"
	}
	return t
}

// BuildGitHubIssueBody is the default issue body: what the issue is
// (signature, category, provider, model), its impact over the last 24
// hours, sample traces, a link back, and the error message. Every value
// taken from events is scrubbed and sits inside a code fence, so error text
// cannot @mention anyone, link anywhere or inject markup. No span attributes
// or payloads are included.
func BuildGitHubIssueBody(in GitHubBodyInput) string {
	issueURL, traceURLs, ids := in.consoleLinks()
	var b strings.Builder
	b.WriteString("Everstack grouped these errors into one issue.\n\n")

	sig := in.Signature
	if strings.TrimSpace(sig) == "" {
		sig = in.Title
	}
	details := []string{"Signature: " + singleLine(truncateRunes(scrubText(sig), maxBodySignature))}
	if c := categoryNames[in.Category]; c != "" {
		details = append(details, "Category:  "+c)
	}
	if p := singleLine(scrubText(in.Provider)); p != "" {
		details = append(details, "Provider:  "+p)
	}
	if m := singleLine(scrubText(in.Model)); m != "" {
		details = append(details, "Model:     "+m)
	}
	b.WriteString(fenced(strings.Join(details, "\n")))
	b.WriteString("\n\n**Impact in the last 24 hours**\n\n")
	fmt.Fprintf(&b, "- Events: %s\n", formatCount(in.Events24h))
	fmt.Fprintf(&b, "- Users: %s\n", formatCount(in.Users24h))
	fmt.Fprintf(&b, "- First seen: %s\n", formatWhen(in.FirstSeen))
	fmt.Fprintf(&b, "- Last seen: %s\n", formatWhen(in.LastSeen))

	msg := in.Message
	if strings.TrimSpace(msg) == "" {
		msg = in.Title
	}
	if strings.TrimSpace(msg) != "" {
		b.WriteString("\n**Error message**\n\n")
		b.WriteString(fenced(truncateRunes(scrubText(msg), maxBodyMessage)))
		b.WriteString("\n")
	}

	if len(ids) > 0 {
		b.WriteString("\n**Sample traces**\n\n")
		for i, id := range ids {
			short := shortTraceID(id)
			if i < len(traceURLs) {
				fmt.Fprintf(&b, "- [`%s`](%s)\n", short, traceURLs[i])
			} else {
				fmt.Fprintf(&b, "- `%s`\n", short)
			}
		}
	}

	b.WriteString("\n")
	if issueURL != "" {
		fmt.Fprintf(&b, "[Open in Everstack](%s)\n", issueURL)
	} else if ValidFingerprint(in.Fingerprint) {
		fmt.Fprintf(&b, "Everstack issue `%s`. This gateway does not link to its console; find the issue by this id under Issues in Everstack.\n", in.Fingerprint)
	}
	return FinalizeGitHubBody(b.String(), in.ShieldedLinks())
}

// bodyTruncatedNote ends a body cut to fit GitHub.
const bodyTruncatedNote = "\n\n[... truncated to fit GitHub's limit ...]"

// FinalizeGitHubBody prepares any body for GitHub, the default one or one
// edited in the console: credentials and personal data scrubbed one line at
// a time (the shielded server-built links and ids excepted), invalid UTF-8
// and NUL dropped, and cut to 65,536 bytes on a character boundary.
//
// Code fences are what keep error text from rendering as markdown, so the
// result is checked: every fence closed, and no line inside a fence that
// could close it early or open another. A body that fails is sent as one
// fenced block. A cut inside a fence closes it.
func FinalizeGitHubBody(body string, shielded []string) string {
	body = strings.ToValidUTF8(body, "")
	body = strings.ReplaceAll(body, "\x00", "")
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	// Shield placeholders are letters only, which no scrub pattern matches.
	// Longer links go first so none is replaced inside another.
	shielded = append([]string(nil), shielded...)
	sort.SliceStable(shielded, func(i, j int) bool { return len(shielded[i]) > len(shielded[j]) })
	placeholders := make([]string, 0, 2*len(shielded))
	for i, link := range shielded {
		if link == "" {
			continue
		}
		ph := "EVSSHIELDEDLINK" + shieldSuffix(i) + "X"
		placeholders = append(placeholders, ph, link)
		body = strings.ReplaceAll(body, link, ph)
	}
	body = scrubText(body)
	if len(placeholders) > 0 {
		body = strings.NewReplacer(placeholders...).Replace(body)
	}
	if !FencesSound(body) {
		body = fenced(body)
	}
	if len(body) > MaxGitHubBody {
		body = cutBody(body)
	}
	return body
}

// fenceOpen reports whether line opens a code fence: up to three spaces,
// then three or more backticks (with no backtick in the info string) or
// tildes. It returns the fence character and length.
func fenceOpen(line string) (byte, int, bool) {
	t := strings.TrimLeft(line, " ")
	if len(line)-len(t) > 3 || len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return 0, 0, false
	}
	c, n := t[0], 0
	for n < len(t) && t[n] == c {
		n++
	}
	if n < 3 || (c == '`' && strings.Contains(t[n:], "`")) {
		return 0, 0, false
	}
	return c, n, true
}

// FencesSound reports whether body's code fences are well formed: each one
// closed, and no line inside one starting with a run of its fence character
// as long as the fence (which could end it, or be read as another fence by
// a looser renderer).
func FencesSound(body string) bool {
	var c byte
	n := 0
	for _, line := range strings.Split(body, "\n") {
		if n == 0 {
			if fc, fn, ok := fenceOpen(line); ok {
				c, n = fc, fn
			}
			continue
		}
		t := strings.TrimLeft(line, " ")
		run := 0
		for run < len(t) && t[run] == c {
			run++
		}
		if run >= n {
			if strings.TrimSpace(t[run:]) != "" || len(line)-len(t) > 3 {
				return false
			}
			n = 0
		}
	}
	return n == 0
}

// cutBody cuts body to MaxGitHubBody bytes with the truncation note, closing
// a fence the cut falls inside.
func cutBody(body string) string {
	cut := MaxGitHubBody - len(bodyTruncatedNote) - 64
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	head := body[:cut]
	var c byte
	n := 0
	for _, line := range strings.Split(head, "\n") {
		if n == 0 {
			if fc, fn, ok := fenceOpen(line); ok {
				c, n = fc, fn
			}
			continue
		}
		t := strings.TrimLeft(line, " ")
		run := 0
		for run < len(t) && t[run] == c {
			run++
		}
		if run >= n && strings.TrimSpace(t[run:]) == "" {
			n = 0
		}
	}
	if n > 0 {
		head += "\n" + strings.Repeat(string(c), n)
	}
	return head + bodyTruncatedNote
}

// shieldSuffix encodes i in letters (a, b, ..., z, ba, bb, ...).
func shieldSuffix(i int) string {
	if i == 0 {
		return "a"
	}
	var out []byte
	for i > 0 {
		out = append([]byte{byte('a' + i%26)}, out...)
		i /= 26
	}
	return string(out)
}
