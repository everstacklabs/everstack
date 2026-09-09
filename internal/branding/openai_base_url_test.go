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
	// Shape 1: a base URL assigned to an OpenAI client, ending at the native
	// prefix. Trailing slash and query string are allowed because a snippet
	// carrying either is just as broken.
	openAIBaseURLOnNativePrefix = regexp.MustCompile(
		`(?i)base_?url\s*[:=]\s*[("'` + "`" + `]+[^"'` + "`" + `\n]*(?:everstack\.ai|EVERSTACK_GATEWAY_URL|localhost:8089)[^"'` + "`" + `\n]*/v1/?(?:[?#][^"'` + "`" + `\n]*)?(?:["'` + "`" + `]|/chat|/embeddings|/models|/responses)`)

	// NOTE ON SCOPE, so this reads as a decision rather than an oversight:
	// shape 2 matches on the URL alone and ignores the auth header. The native
	// prefix IS a working surface when paired with x-evs-api-key -- confirmed
	// live:
	//
	//	/v1/chat/completions + x-evs-api-key   -> 401 "Invalid API key" (reaches validation)
	//	/v1/chat/completions + Bearer          -> 401 "use x-evs-api-key..."
	//
	// So a future snippet correctly documenting the native surface with the
	// native header would be flagged here. No such snippet exists today. That
	// is deliberate: this guard enforces the policy that customer-facing
	// snippets always use /openai/v1, rather than merely detecting the bug. If
	// you ever need to publish a native-header example, add a narrow exemption
	// with a comment -- do not widen the pattern.

	// Shape 2: the URL appearing bare, with no base_url token anywhere -- a raw
	// curl with the URL as a positional argument, an unquoted env var, a CLI
	// flag, a YAML scalar. The first version of this guard only knew shape 1,
	// because shape 1 was the bug I had just finished fixing. The shape that
	// survived it was a curl on the API Reference landing page, published for
	// as long as the rest, so this matches an OpenAI-compat verb on the native
	// prefix regardless of the syntax around it.
	openAICompatVerbOnNativePrefix = regexp.MustCompile(
		`(?i)(?:everstack\.ai|EVERSTACK_GATEWAY_URL\}?|localhost:8089)/v1/(?:chat/completions|embeddings|responses|models\b)`)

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

	// The repo README is published twice over -- on the GitHub landing page and
	// again through the CE projection allowlist (sync-public-repo.sh:111) -- so
	// it is the first snippet an OSS reader copies. It sat outside the four
	// directories above and carried a /v1 quick-start using the retired
	// x-mf-api-key header, which is exactly the failure this guard exists to
	// prevent: the guard did not cover the shape, or the location, the bug took.
	rootFiles := []string{"README.md"}

	var offenders []string

	for _, name := range rootFiles {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(content), "\n") {
			probe := strings.ReplaceAll(line, "/openai/v1", "/openai/[ok]")
			switch {
			case openAIBaseURLOnNativePrefix.MatchString(probe),
				openAICompatVerbOnNativePrefix.MatchString(probe):
				offenders = append(offenders, name+":"+itoa(i+1)+"  (/v1 rejects Bearer; use /openai/v1)")
			case unresolvableExampleHost.MatchString(probe):
				offenders = append(offenders, name+":"+itoa(i+1)+"  (everstack.internal does not resolve)")
			}
		}
	}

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
				case openAIBaseURLOnNativePrefix.MatchString(probe),
					openAICompatVerbOnNativePrefix.MatchString(probe):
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
