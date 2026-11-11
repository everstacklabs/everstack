package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// styler applies ANSI styling when color is on and is a no-op otherwise, so
// the same rendering code serves terminals, NO_COLOR and pipes.
type styler struct {
	color bool
}

func (s styler) wrap(code, text string) string {
	if !s.color || text == "" {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s styler) bold(t string) string   { return s.wrap("1", t) }
func (s styler) dim(t string) string    { return s.wrap("2", t) }
func (s styler) red(t string) string    { return s.wrap("31", t) }
func (s styler) green(t string) string  { return s.wrap("32", t) }
func (s styler) yellow(t string) string { return s.wrap("33", t) }
func (s styler) cyan(t string) string   { return s.wrap("36", t) }

// truncate shortens s to at most max runes, ending with the ellipsis when it
// had to cut. A max below 1 means no limit.
func truncate(s string, max int, ellipsis string) string {
	if max < 1 || utf8.RuneCountInString(s) <= max {
		return s
	}
	keep := max - utf8.RuneCountInString(ellipsis)
	if keep < 1 {
		keep = 1
	}
	runes := []rune(s)
	return strings.TrimRight(string(runes[:keep]), " ") + ellipsis
}

// oneLine collapses every run of whitespace, newlines included, to a single
// space so a multi-line value fits on one terminal row.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// maxArgValueRunes caps a single argument value in the compact view.
const maxArgValueRunes = 60

// compactArgs renders a tool call's JSON arguments as `key: value, key: value`
// in their original order. Long strings are cut, nested values are summarised.
// Arguments that are not a JSON object are shown as collapsed text.
func compactArgs(raw string, ellipsis string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" || raw == "null" {
		return ""
	}
	pairs, ok := orderedObject(raw)
	if !ok {
		return oneLine(raw)
	}
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p.key+": "+compactValue(p.value, ellipsis))
	}
	return strings.Join(parts, ", ")
}

type jsonPair struct {
	key   string
	value json.RawMessage
}

// orderedObject decodes a JSON object while keeping the key order the model
// produced, which a map would lose.
func orderedObject(raw string) ([]jsonPair, bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, false
	}
	var pairs []jsonPair
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		pairs = append(pairs, jsonPair{key: key, value: value})
	}
	return pairs, true
}

func compactValue(raw json.RawMessage, ellipsis string) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return string(trimmed)
		}
		return strconv.Quote(truncate(oneLine(s), maxArgValueRunes, ellipsis))
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return string(trimmed)
		}
		if compact := compactJSON(trimmed); utf8.RuneCountInString(compact) <= maxArgValueRunes {
			return compact
		}
		return fmt.Sprintf("[%d items]", len(items))
	case '{':
		if compact := compactJSON(trimmed); utf8.RuneCountInString(compact) <= maxArgValueRunes {
			return compact
		}
		return "{" + ellipsis + "}"
	default:
		return string(trimmed)
	}
}

func compactJSON(raw []byte) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(raw)
	}
	return buf.String()
}

// formatDuration renders a millisecond count the way a person reads it:
// 412ms, 2.1s, 1m 12s.
func formatDuration(ms int64) string {
	switch {
	case ms < 0:
		return "0ms"
	case ms < 1000:
		return fmt.Sprintf("%dms", ms)
	case ms < 60_000:
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	default:
		d := time.Duration(ms) * time.Millisecond
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	}
}

// formatCount adds thousands separators: 12345 becomes 12,345.
func formatCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		return "-" + formatCount(-n)
	}
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	lead := len(s) % 3
	if lead > 0 {
		b.WriteString(s[:lead])
	}
	for i := lead; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// relativeTime renders how long ago t was, for session listings.
func relativeTime(t, now time.Time) string {
	if t.IsZero() || t.Unix() <= 0 {
		return "-"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}
