package returnurl

import "testing"

func TestResolve(t *testing.T) {
	const fallback = "/login"

	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"empty", "", fallback},
		{"root", "/", "/"},
		{"relative path", "/acme/settings?tab=1#x", "/acme/settings?tab=1#x"},
		{"relative path with encoded query", "/acme?q=100%25", "/acme?q=100%25"},
		{"uppercase host", "https://APP.EVERSTACK.AI/acme", "https://app.everstack.ai/acme"},
		{"uppercase scheme", "HTTPS://app.everstack.ai/acme", "https://app.everstack.ai/acme"},
		{"prefix lookalike", "https://app.everstack.ai.evil.com", fallback},
		{"registrable lookalike", "https://evil-everstack.ai", fallback},
		{"protocol-relative", "//evil.com", fallback},
		{"slash-backslash", "/\\evil.com", fallback},
		{"backslash-backslash", "\\\\evil.com", fallback},
		{"backslash in path", "/acme\\..\\evil", fallback},
		{"scheme without slashes", "https:evil.com", fallback},
		{"javascript", "javascript:alert(1)", fallback},
		{"encoded protocol-relative", "%2F%2Fevil.com", fallback},
		{"encoded slash after slash", "/%2F/evil.com", fallback},
		{"encoded slash after slash, lowercase", "/%2f/evil.com", fallback},
		{"encoded backslash after slash", "/%5Cevil.com", fallback},
		{"encoded slash on platform URL", "https://app.everstack.ai/%2F/evil.com", "/login"},
		{"http platform host", "http://app.everstack.ai/acme", fallback},
		{"foreign host", "https://evil.com", fallback},
		{"leading space", " //evil.com", fallback},
		{"trailing space", "/acme ", fallback},
		{"tab", "/\t/evil.com", fallback},
		{"newline", "/acme\n//evil.com", fallback},
		{"null byte", "/acme\x00", fallback},
		{"relative without slash", "evil.com", fallback},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Resolve(tc.raw, cloud, fallback); got != tc.want {
				t.Fatalf("Resolve(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestResolveWithoutCloudConfigAcceptsOnlyRelative(t *testing.T) {
	if got := Resolve("https://app.everstack.ai/acme", "", "/"); got != "/" {
		t.Fatalf("absolute target without cloud config = %q, want fallback", got)
	}
	if got := Resolve("/acme", "", "/"); got != "/acme" {
		t.Fatalf("relative target without cloud config = %q, want /acme", got)
	}
}

func TestSameRegistrableDomain(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"acme.eu-gra-1.everstack.ai", "app.everstack.ai", true},
		{"APP.everstack.ai:443", "app.everstack.ai", true},
		{"evil-everstack.ai", "app.everstack.ai", false},
		{"app.everstack.ai.evil.com", "app.everstack.ai", false},
	}
	for _, tc := range cases {
		if got := SameRegistrableDomain(tc.a, tc.b); got != tc.want {
			t.Fatalf("SameRegistrableDomain(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestPath(t *testing.T) {
	cases := map[string]string{
		"":                           "/",
		"/":                          "/",
		"/traces?id=1#span":          "/traces?id=1#span",
		"//evil.com":                 "/",
		"/\\evil.com":                "/",
		"/\tevil.com":                "/",
		"/%2F/evil.com":              "/",
		"/%5Cevil.com":               "/",
		"https://evil.com":           "/",
		"https://app.everstack.ai/x": "/",
		"javascript:alert(1)":        "/",
		"traces":                     "/",
	}
	for raw, want := range cases {
		if got := Path(raw, "/"); got != want {
			t.Fatalf("Path(%q) = %q, want %q", raw, got, want)
		}
	}
}
