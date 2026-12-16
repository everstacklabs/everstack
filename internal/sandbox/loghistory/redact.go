package loghistory

import (
	"regexp"
	"slices"
	"strings"
)

// Redacted replaces every secret the redactor recognises.
const Redacted = "[REDACTED]"

// Redaction is best effort: it catches the shapes secrets usually take in
// command lines and output (headers, key=value pairs, provider key formats,
// credentials in URLs, PEM blocks). It runs before truncation so a secret is
// never cut in half and missed.
const secretName = `[a-z0-9_.-]*?(?:password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|license[_-]?key|credential|[a-z0-9]+[_.-]key|[_.-]pass)(?:[_.-][a-z0-9]+)*`

var (
	reSecretPrefix   = regexp.MustCompile(`(?i)(?:^|[\s;|&(])(?:--?(?:password|passwd|token|api[-_]?key|secret|client-secret|access-key|license-key)(?:=|[ \t]+)|-p)|\b` + secretName + `\b["']?[ \t]*[=:][ \t]*`)
	reNetRC          = regexp.MustCompile(`(?im)(?:^[ \t]*|\b(?:machine|default)\b[^\r\n]*?[ \t])(?:password|passwd)[ \t]+`)
	reEscapedJSON    = regexp.MustCompile(`(?i)(\\"` + secretName + `\\"[ \t]*:[ \t]*\\")(?:[^"\\]|\\{2}.|\\{3}")*(\\")`)
	rePrivateHeaders = regexp.MustCompile(`(?i)(["'])(authorization|proxy-authorization|cookie|set-cookie):[ \t]*(?:(?:Bearer|Basic|Token)[ \t]+)?`)
	reJSONHeader     = regexp.MustCompile(`(?i)("(?:authorization|proxy-authorization|cookie|set-cookie)"[ \t]*:[ \t]*")(?:[^"\\]|\\.)*(")`)
	rePlainHeader    = regexp.MustCompile(`(?im)(^|[ \t])(authorization|proxy-authorization|cookie|set-cookie):[ \t]*((?:Bearer|Basic|Token)[ \t]+)?[^\r\n]*`)
	reAuthHeader     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([a-z0-9._~+/=-]+)`)
	reURLCreds       = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s@]+@`)
	reSignedQuery    = regexp.MustCompile(`(?im)((?:^|[?& \t])(?:x-amz-signature|sig)=)[^&\s#"'<>]+`)
	reSlackHook      = regexp.MustCompile(`(?i)\bhttps?://hooks\.slack\.com/services/[^\s"'<>]+`)
	reCurl           = regexp.MustCompile(`(?i)(?:^|[ \t/])curl\b`)
	reMySQL          = regexp.MustCompile(`(?i)(?:^|[ \t/])(?:mysql(?:admin|binlog|check|dump|import|show|slap)?|mariadb(?:-dump|-admin|-import)?)\b`)
	reCurlUser       = regexp.MustCompile(`(?:^|[ \t])(?:-u[ \t]*|--user(?:=|[ \t]+))`)
	reMySQLPassword  = regexp.MustCompile(`(?:^|[ \t])-p[ \t]*`)
	reKeyShapes      = regexp.MustCompile(`\b(?:sk-ant-[A-Za-z0-9_-]{16,}|sk-(?:proj-)?[A-Za-z0-9_-]{16,}|(?:[sr]k_(?:live|test)_|whsec_)[A-Za-z0-9_-]+|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abpr]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,}|evs_[A-Za-z0-9_-]{16,}|glpat-[A-Za-z0-9_-]{16,})`)
	reJWT            = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)
	rePEMBegin       = regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)
	rePEMEnd         = regexp.MustCompile(`-----END (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`)
	reSecretEnvName  = regexp.MustCompile(`(?:^|[_.-])(?:TOKEN|SECRET|KEY|PASSWORD|PASSWD|PWD|PASS|AUTH|AUTHORIZATION|CREDENTIALS?|PRIVATE|DSN)(?:$|[_.-])`)
)

const (
	minEnvSecretBytes      = 8
	minNamedEnvSecretBytes = 4
)

// EnvironmentRedactor removes likely secrets even when an app prints them
// without their variable names. Match longer values first when they overlap.
func EnvironmentRedactor(environments ...map[string]string) func(string) string {
	values := map[string]struct{}{}
	for _, env := range environments {
		for name, value := range env {
			name = strings.ToUpper(name)
			if strings.HasPrefix(name, "WEBHOOK_") {
				continue
			}
			namedSecret := reSecretEnvName.MatchString(name)
			if isEnvSecret(value, namedSecret) {
				values[value] = struct{}{}
			}
			if strings.Contains(value, "\n") {
				for line := range strings.SplitSeq(value, "\n") {
					line = strings.TrimSuffix(line, "\r")
					if len(line) >= minEnvSecretBytes && isEnvSecret(line, namedSecret) {
						values[line] = struct{}{}
					}
				}
			}
		}
	}
	if len(values) == 0 {
		return func(s string) string { return s }
	}
	keys := make([]string, 0, len(values))
	for value := range values {
		keys = append(keys, value)
	}
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) })
	pairs := make([]string, 0, 2*len(keys))
	for _, value := range keys {
		pairs = append(pairs, value, Redacted)
	}
	return strings.NewReplacer(pairs...).Replace
}

func isEnvSecret(value string, namedSecret bool) bool {
	if len(value) < minNamedEnvSecretBytes {
		return false
	}
	if namedSecret || reURLCreds.MatchString(value) {
		return true
	}
	if len(value) < minEnvSecretBytes || strings.Contains(value, "://") {
		return false
	}
	var lower, upper, digit, symbol bool
	for _, c := range value {
		switch {
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= '0' && c <= '9':
			digit = true
		case c == '\r' || c == '\n':
		case c == ' ' || c == '\t':
			return false
		default:
			symbol = true
		}
	}
	return (lower || upper) && digit || lower && upper && symbol
}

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

var (
	jobKeyFlag    = regexp.MustCompile(`(?i)(?:^|[\s;|&(])--?(?:(?:signing|auth|private)[-_]?)?key(?:=|[ \t]+)`)
	jobCredential = regexp.MustCompile(`(?i)tskey-[a-z0-9_-]+|[a-f0-9]{64,}|[a-z][a-z0-9+.-]*://[^\s"'<>]+`)
)

// RedactJobText also hides tailnet keys, webhook signing keys (32 bytes
// encoded as hex), and entire connection URLs in stored job definitions.
func RedactJobText(s string) string {
	text := redactSecretValues(RedactString(s), jobKeyFlag, false)
	return jobCredential.ReplaceAllString(text, Redacted)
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
	// A header supplied as a quoted shell argument ends at that quote.
	// Process these before plain headers so the following arguments survive.
	s = redactQuotedHeaders(s)
	s = reJSONHeader.ReplaceAllString(s, "${1}"+Redacted+"${2}")
	s = rePlainHeader.ReplaceAllString(s, "${1}${2}: ${3}"+Redacted)
	s = reURLCreds.ReplaceAllString(s, "${1}"+Redacted+"@")
	s = reSignedQuery.ReplaceAllString(s, "${1}"+Redacted)
	s = reSlackHook.ReplaceAllString(s, Redacted)
	s = reAuthHeader.ReplaceAllString(s, "${1} "+Redacted)
	s = reEscapedJSON.ReplaceAllString(s, "${1}"+Redacted+"${2}")
	s = redactSecretValues(s, reSecretPrefix, true)
	s = redactSecretValues(s, reNetRC, false)
	s = redactCommandFlags(s)
	s = reKeyShapes.ReplaceAllString(s, Redacted)
	return reJWT.ReplaceAllString(s, Redacted)
}

func redactQuotedHeaders(s string) string {
	var out strings.Builder
	last := 0
	for _, match := range rePrivateHeaders.FindAllStringIndex(s, -1) {
		start, value := match[0], match[1]
		if start < last {
			continue
		}
		out.WriteString(s[last:value])
		out.WriteString(Redacted)
		last = len(s)
		for i := value; i < len(s); i++ {
			if s[i] == s[start] {
				last = i
				break
			}
			if s[start] == '"' && s[i] == '\\' {
				i++
			}
		}
	}
	out.WriteString(s[last:])
	return out.String()
}

func redactCommandFlags(s string) string {
	if !reCurl.MatchString(s) && !reMySQL.MatchString(s) {
		return s
	}
	// Scan shell command segments, respecting quotes for separators. Short
	// flags only have these meanings inside the corresponding command.
	var out strings.Builder
	start := 0
	for start < len(s) {
		end := start
		for end < len(s) && !strings.ContainsRune(";|&\n", rune(s[end])) {
			if next, _ := secretValueEnd(s, end, false); next > end {
				end = next
			} else {
				end++
			}
		}
		cmd := s[start:end]
		if reCurl.MatchString(cmd) {
			cmd = redactSecretValues(cmd, reCurlUser, false)
		}
		if reMySQL.MatchString(cmd) {
			cmd = redactSecretValues(cmd, reMySQLPassword, false)
		}
		out.WriteString(cmd)
		if end < len(s) {
			out.WriteByte(s[end])
		}
		start = end + 1
	}
	return out.String()
}

func redactSecretValues(s string, prefixes *regexp.Regexp, ambiguousShortFlag bool) string {
	var out strings.Builder
	last := 0
	for _, match := range prefixes.FindAllStringIndex(s, -1) {
		start, value := match[0], match[1]
		if start < last || value == len(s) {
			continue
		}
		prefix := s[start:value]
		quote := s[value]
		quoted := quote == '"' || quote == '\''
		if ambiguousShortFlag && strings.HasSuffix(strings.ToLower(prefix), "-p") && !quoted {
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
