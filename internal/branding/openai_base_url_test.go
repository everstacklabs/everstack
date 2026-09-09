package branding

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The gateway exposes two prefixes and they are not interchangeable. /v1 is the
// native REST surface and it explicitly REJECTS Authorization: Bearer, telling
// the caller to use x-evs-api-key. /openai/v1 is the OpenAI-wire-compatible
// surface: withOpenAIRoundTrip maps Bearer onto the api-key header, reshapes
// the model list, and converts errors to OpenAI's shape.
//
// Every published quick-start had this wrong. The flagship docs quick-start
// told customers to send `Authorization: Bearer YOUR_EVERSTACK_API_KEY` at
// .../v1/chat/completions, which can never authenticate, and eight comparison
// pages shipped a base_url on a host that does not resolve at all. Verified
// against the live endpoint on 2026-09-08:
//
//	/v1/chat/completions        -> 401 "Invalid authorization token; use x-evs-api-key"
//	/openai/v1/chat/completions -> 401 "Invalid API key"   (key checked, shape correct)
//
// The mistake is invisible in review because both URLs look plausible, so it is
// guarded here rather than left to the next person copying an existing snippet.
var (
	// An OpenAI-client base URL pointing at one of our hosts but ending in /v1.
	openAIBaseURLOnNativePrefix = regexp.MustCompile(
		`(?i)base_?url\s*[:=]\s*[("'` + "`" + `]+[^"'` + "`" + `\n]*(?:everstack\.ai|EVERSTACK_GATEWAY_URL|localhost:8089)[^"'` + "`" + `\n]*/v1(?:["'` + "`" + `]|/chat|/embeddings|/models)`)

	// A host we have never owned; it was published on eight comparison pages.
	unresolvableExampleHost = regexp.MustCompile(`everstack\.internal(?:[/"'` + "`" + `)\s]|$)`)
)

func TestPublishedOpenAISnippetsUseTheCompatiblePrefix(t *testing.T) {
	root := repoRoot(t)

	// Only customer-facing surfaces. Server code legitimately routes /v1.
	published := []string{
		filepath.Join("apps", "docs", "content"),
		filepath.Join("apps", "docs", "src"),
		filepath.Join("apps", "landing", "src"),
		filepath.Join("apps", "landing", "content"),
	}

	var offenders []string
	for _, dir := range published {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); err != nil {
			continue // app not present in this checkout
		}
		err := filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			if info.IsDir() {
				switch info.Name() {
				case "node_modules", "dist", ".next", "build":
					return filepath.SkipDir
				}
				return nil
			}
			switch filepath.Ext(path) {
			case ".ts", ".tsx", ".mdx", ".md":
			default:
				return nil
			}
			content, readErr := os.ReadFile(path)
			if readErr != nil {
				return nil
			}
			for i, line := range strings.Split(string(content), "\n") {
				// .example.com is the reserved documentation domain and is
				// used deliberately for the self-hosted MCP example.
				if strings.Contains(line, "everstack.internal.example.com") {
					continue
				}
				// RE2 has no lookbehind and /openai/v1 also ends in /v1, so
				// neutralise the correct form before testing for the wrong one.
				probe := strings.ReplaceAll(line, "/openai/v1", "/openai/[ok]")

				rel, _ := filepath.Rel(root, path)
				switch {
				case openAIBaseURLOnNativePrefix.MatchString(probe):
					offenders = append(offenders, rel+":"+itoa(i+1)+"  (/v1 rejects Bearer; use /openai/v1)")
				case unresolvableExampleHost.MatchString(probe):
					offenders = append(offenders, rel+":"+itoa(i+1)+"  (everstack.internal does not resolve)")
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", dir, err)
		}
	}

	if len(offenders) > 0 {
		t.Fatalf("published OpenAI snippets that cannot authenticate (%d):\n  %s\n\n"+
			"Use https://{instance}.{region}.everstack.ai/openai/v1 with Authorization: Bearer.",
			len(offenders), strings.Join(offenders, "\n  "))
	}
}
