package secretlog

import (
	"regexp"
	"strings"
)

// secretKeys are the key names whose values ScrubCredentials redacts.
const secretKeys = `(?:api[_-]?key|access[_-]?token|auth[_-]?token|refresh[_-]?token|client[_-]?secret|secret[_-]?key|secret|password|passwd|pwd|token)`

// credentialPatterns are the credential shapes ScrubCredentials removes from
// free text that may leave the system: stack traces, error messages and
// issue bodies sent to third parties. Each keeps what names the credential
// and replaces the secret itself. Order matters: URL userinfo before the
// key=value pairs, so a password inside a URL is handled once.
//
// No pattern may match a line break: ScrubCredentials applies them one line
// at a time, and a pattern spanning lines could delete the line that closes
// a code fence around the text (an issue body would then render error text
// as live markdown). Use [ \t] rather than \s, and exclude \n from negated
// classes.
var credentialPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	// scheme://user:password@host (database and broker connection strings).
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s/:@'"]+:)[^\s@/'"]+@`), "${1}[redacted]@"},
	// Authorization headers and bare bearer tokens.
	{regexp.MustCompile(`(?i)\b(authorization["']?[ \t]*[:=][ \t]*["']?(?:bearer|basic|token)[ \t]+)[A-Za-z0-9._~+/=-]+`), "${1}[redacted]"},
	{regexp.MustCompile(`(?i)\b(bearer[ \t]+)[A-Za-z0-9._~+/=-]{8,}`), "${1}[redacted]"},
	// JSON web tokens: three base64url segments, the first a JSON header.
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`), "[redacted-jwt]"},
	// GitHub tokens: personal, OAuth, user-to-server, server-to-server,
	// refresh, and fine-grained personal access tokens.
	{regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,})`), "[redacted-github-token]"},
	// Stripe secret and restricted keys.
	{regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{10,}`), "[redacted-stripe-key]"},
	// Google API keys, bare or as a key= query parameter.
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), "[redacted-google-key]"},
	{regexp.MustCompile(`([?&]key=)[^&#\s"']+`), "${1}[redacted]"},
	// Slack tokens.
	{regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`), "[redacted-slack-token]"},
	// sk-... API keys (OpenAI sk-proj-..., Everstack sk-mf-..., and the like).
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`), "sk-[redacted]"},
	// AWS access key ids.
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "[redacted-aws-key]"},
	// key=value and "key": "value" pairs naming a secret: quoted values keep
	// their quotes, and a value already redacted is left alone. A quote left
	// open on the line redacts to the end of the line, never past it.
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?[ \t]*[:=][ \t]*)"[^"\n]*"`), `${1}"[redacted]"`},
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?[ \t]*[:=][ \t]*)'[^'\n]*'`), `${1}'[redacted]'`},
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?[ \t]*[:=][ \t]*)"[^"\n]*$`), `${1}"[redacted]`},
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?[ \t]*[:=][ \t]*)'[^'\n]*$`), `${1}'[redacted]`},
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?[ \t]*[:=][ \t]*)[^\s&,;"'<>)\[][^\s&,;"'<>)]*`), "${1}[redacted]"},
}

var (
	pemBegin = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	pemEnd   = regexp.MustCompile(`-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	// pemBody is a line a PEM block's body is made of: base64 (64 columns
	// in practice; at least 16 here, so ordinary words never match), a
	// legacy Proc-Type or DEK-Info header, or a blank line.
	pemBody = regexp.MustCompile(`^[ \t]*(?:[A-Za-z0-9+/=]{16,}|(?:Proc-Type|DEK-Info):[^\n]*)?[ \t]*$`)
)

// ScrubCredentials removes credentials from text meant to be shown or sent
// on: connection-string passwords, Authorization and bearer tokens, JWTs,
// GitHub, Stripe, Google, Slack, sk- style and AWS keys, PEM private key
// blocks and key=value secrets, plus everything Redact handles. It
// over-redacts rather than under-redacts: a source line such as
// `password = load()` loses its right-hand side.
//
// It works one line at a time and never removes a line break or a line
// that is not part of a private key, so markdown structure around the text
// (code fences) survives it.
func ScrubCredentials(text string) string {
	if text == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	inKey := false
	for _, line := range lines {
		if inKey {
			if loc := pemEnd.FindStringIndex(line); loc != nil {
				inKey = false
				line = line[loc[1]:]
				if strings.TrimSpace(line) == "" {
					continue
				}
			} else if pemBody.MatchString(line) {
				continue
			} else {
				// Not key material: the block ended without its END line
				// (cut off, say). Stop dropping lines; keep this one.
				inKey = false
			}
		}
		if loc := pemBegin.FindStringIndex(line); loc != nil {
			rest := line[loc[1]:]
			if end := pemEnd.FindStringIndex(rest); end != nil {
				line = line[:loc[0]] + "[redacted-private-key]" + rest[end[1]:]
			} else {
				line, inKey = line[:loc[0]]+"[redacted-private-key]", true
			}
		}
		out = append(out, scrubLine(line))
	}
	return strings.Join(out, "\n")
}

func scrubLine(line string) string {
	line = Redact(line)
	for _, p := range credentialPatterns {
		line = p.re.ReplaceAllString(line, p.repl)
	}
	return line
}
