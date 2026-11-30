package secretlog

import "regexp"

// secretKeys are the key names whose values ScrubCredentials redacts.
const secretKeys = `(?:api[_-]?key|access[_-]?token|auth[_-]?token|refresh[_-]?token|client[_-]?secret|secret[_-]?key|secret|password|passwd|pwd|token)`

// credentialPatterns are the credential shapes ScrubCredentials removes from
// free text that may leave the system: stack traces, error messages and
// issue bodies sent to third parties. Each keeps what names the credential
// and replaces the secret itself. Order matters: URL userinfo before the
// key=value pairs, so a password inside a URL is handled once.
var credentialPatterns = []struct {
	re   *regexp.Regexp
	repl string
}{
	// scheme://user:password@host (database and broker connection strings).
	{regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s/:@'"]+:)[^\s@/'"]+@`), "${1}[redacted]@"},
	// Authorization headers and bare bearer tokens.
	{regexp.MustCompile(`(?i)\b(authorization["']?\s*[:=]\s*["']?(?:bearer|basic|token)\s+)[A-Za-z0-9._~+/=-]+`), "${1}[redacted]"},
	{regexp.MustCompile(`(?i)\b(bearer\s+)[A-Za-z0-9._~+/=-]{8,}`), "${1}[redacted]"},
	// sk-... API keys (OpenAI sk-proj-..., Everstack sk-mf-..., and the like).
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`), "sk-[redacted]"},
	// AWS access key ids.
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "[redacted-aws-key]"},
	// key=value and "key": "value" pairs naming a secret: quoted values keep
	// their quotes, and a value already redacted is left alone.
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?\s*[:=]\s*)"[^"]*"`), `${1}"[redacted]"`},
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?\s*[:=]\s*)'[^']*'`), `${1}'[redacted]'`},
	{regexp.MustCompile(`(?i)\b(` + secretKeys + `["']?\s*[:=]\s*)[^\s&,;"'<>)\[][^\s&,;"'<>)]*`), "${1}[redacted]"},
}

// ScrubCredentials removes credentials from text meant to be shown or sent
// on: connection-string passwords, Authorization and bearer tokens, sk-
// style API keys, AWS access key ids and key=value secrets, plus everything
// Redact handles. It over-redacts rather than under-redacts: a source line
// such as `password = load()` loses its right-hand side.
func ScrubCredentials(text string) string {
	if text == "" {
		return text
	}
	text = Redact(text)
	for _, p := range credentialPatterns {
		text = p.re.ReplaceAllString(text, p.repl)
	}
	return text
}
