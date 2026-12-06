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
	return redactLine(r.redactPEM(s))
}

func (r *Redactor) redactPEM(s string) string {
	if r.inPEM {
		if rePEMEnd.MatchString(s) {
			r.inPEM = false
		}
		return Redacted
	}
	if loc := rePEMBegin.FindStringIndex(s); loc != nil {
		r.inPEM = !rePEMEnd.MatchString(s[loc[1]:])
		return s[:loc[0]] + Redacted
	}
	return s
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
		out.WriteString(red.redactPEM(line))
		if found {
			out.WriteByte('\n')
		}
	}
	return redactLine(out.String())
}

func redactLine(s string) string {
	s = reURLCreds.ReplaceAllString(s, "${1}"+Redacted+"@")
	s = reAuthHeader.ReplaceAllString(s, "${1} "+Redacted)
	s = redactSecretValues(s)
	s = reKeyShapes.ReplaceAllString(s, Redacted)
	return reJWT.ReplaceAllString(s, Redacted)
}

func redactSecretValues(s string) string {
	var out strings.Builder
	last := 0
	for _, match := range reSecretPrefix.FindAllStringIndex(s, -1) {
		start, value := match[0], match[1]
		if start < last || value == len(s) {
			continue
		}
		prefix := s[start:value]
		quote := s[value]
		quoted := quote == '"' || quote == '\''
		// The short flag is ambiguous. Recognize an attached quoted value.
		if strings.HasSuffix(strings.ToLower(prefix), "-p") && !quoted {
			continue
		}
		end, closed := secretValueEnd(s, value, strings.ContainsAny(prefix, "\"'"))
		if end == value {
			continue
		}
		out.WriteString(s[last:value])
		if quoted {
			out.WriteByte(quote)
		}
		out.WriteString(Redacted)
		if quoted && closed {
			out.WriteByte(quote)
		}
		last = end
	}
	out.WriteString(s[last:])
	return out.String()
}

// secretValueEnd reads one value. Shell arguments can concatenate quoted and
// unquoted segments. A single-quoted shell segment treats backslashes literally.
func secretValueEnd(s string, start int, structured bool) (end int, closed bool) {
	var quote byte
	for i := start; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && quote != '\'':
			if i+1 < len(s) {
				i++
			}
		case quote != 0:
			if c == quote {
				quote = 0
				if structured {
					return i + 1, true
				}
			}
		case c == '"' || c == '\'':
			quote = c
		case strings.IndexByte(" \t\r\n;&|<>()", c) >= 0 ||
			(structured && strings.IndexByte(",}]", c) >= 0):
			return i, true
		}
	}
	return len(s), quote == 0
}
