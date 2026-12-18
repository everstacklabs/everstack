package service

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

var noticeAt = time.Date(2026, 10, 4, 18, 32, 0, 0, time.UTC)

// visibleText strips tags and the head, collapsing whitespace, so copy
// assertions read like what the recipient sees.
func visibleText(html string) string {
	html = regexp.MustCompile(`(?s)<head>.*</head>`).ReplaceAllString(html, "")
	html = regexp.MustCompile(`</?(strong|a|span)\b[^>]*>`).ReplaceAllString(html, "")
	html = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(html, " ")
	html = strings.NewReplacer("&#39;", "'", "&amp;", "&", "&#43;", "+").Replace(html)
	return strings.Join(strings.Fields(html), " ")
}

func assertClean(t *testing.T, subject, html string) {
	t.Helper()
	for _, banned := range []string{"\u2014", "\u2013", "idfusion", "<no value>", "removed from everstack", "added to everstack", "Your Link payment method"} {
		if strings.Contains(subject+html, banned) {
			t.Errorf("rendered email contains %q", banned)
		}
	}
	// The org is never a bare grey subtitle under the headline any more.
	if strings.Contains(html, `<p style="color: #71717a; font-size: 14px; margin: 0 0 24px;">`) {
		t.Error("rendered email still has the bare organization subtitle")
	}
}

func assertText(t *testing.T, name, html string, wants ...string) {
	t.Helper()
	text := visibleText(html)
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s: missing %q\n%s", name, want, text)
		}
	}
}
