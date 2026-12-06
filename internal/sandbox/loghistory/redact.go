package loghistory

import (
	"regexp"
	"strings"
)

// Redacted replaces every secret the redactor recognises.
const Redacted = "[REDACTED]"

// Redaction is best effort: it catches the shapes secrets usually take in
// command lines and output (headers, key=value pairs, provider key formats,
// credentials in URLs, PEM blocks). It runs before truncation so a secret is
// never cut in half and missed.
const secretValue = `(?:"[^"]*"|'[^']*'|[^\s"'&,;]+)`

var (
	reAuthHeader = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([a-z0-9._~+/=-]+)`)
	reURLCreds   = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s@]+@`)
	reKeyShapes  = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-(?:proj-)?[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abpr]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|evs_[A-Za-z0-9_-]{16,}|glpat-[A-Za-z0-9_-]{16,})`)
	reJWT        = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	rePEMEnd     = regexp.MustCompile(`-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----`)
)

// Redactor carries PEM state across the lines of a block.
type Redactor struct {
	inPEM bool
}

func (r *Redactor) Line(s string) string {
	if r.inPEM {
		if rePEMEnd.MatchString(s) {
			r.inPEM = false
		}
		return Redacted
	}
	if loc := rePEMBegin.FindStringIndex(s); loc != nil {
		r.inPEM = !rePEMEnd.MatchString(s[loc[1]:])
		return redactLine(s[:loc[0]]) + Redacted
	}
	return redactLine(s)
}

// RedactString redacts a command or lifecycle message, including multiline PEM.
func RedactString(s string) string {
	red := &Redactor{}
	if !strings.Contains(s, "\n") {
		return red.Line(s)
	}
	var out strings.Builder
	for line, found := "", true; found; {
		line, s, found = strings.Cut(s, "\n")
		out.WriteString(red.Line(line))
		if found {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func redactLine(s string) string {
	s = reURLCreds.ReplaceAllString(s, "${1}"+Redacted+"@")
	s = reAuthHeader.ReplaceAllString(s, "${1} "+Redacted)
	s = replaceSecretValue(reSecretFlag, s)
	s = replaceSecretValue(reSecretPair, s)
	s = reKeyShapes.ReplaceAllString(s, Redacted)
	return reJWT.ReplaceAllString(s, Redacted)
}

func replaceSecretValue(re *regexp.Regexp, s string) string {
	return re.ReplaceAllStringFunc(s, func(match string) string {
		parts := re.FindStringSubmatch(match)
		value := strings.TrimPrefix(match, parts[1])
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
			return parts[1] + value[:1] + Redacted + value[len(value)-1:]
		}
		return parts[1] + Redacted
	})
}
