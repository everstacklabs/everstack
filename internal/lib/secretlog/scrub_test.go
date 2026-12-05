package secretlog

import (
	"strings"
	"testing"
)

var awsExampleKey = "AKIA" + "IOSFODNN7EXAMPLE"

func TestScrubCredentials(t *testing.T) {
	projectKey := "sk-proj-" + strings.Repeat("A", 48)
	apiKey := "sk-" + strings.Repeat("B", 48)
	cases := []struct {
		in       string
		gone     string
		keepPart string
	}{
		{"connect postgres://app:hunter2@db.internal:5432/main failed", "hunter2", "postgres://app:[redacted]@db.internal:5432/main"},
		{"redis://default:p%40ss@cache:6379", "p%40ss", "redis://default:[redacted]@cache"},
		{"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.sig", "eyJhbGciOiJIUzI1NiJ9", "Authorization: Bearer [redacted]"},
		{`headers={"authorization": "Basic dXNlcjpwYXNz"}`, "dXNlcjpwYXNz", `"authorization": "Basic [redacted]`},
		{"curl -H 'bearer abcdefghij123'", "abcdefghij123", "bearer [redacted]"},
		{"openai.AuthenticationError: Incorrect API key provided: " + projectKey + ".", strings.Repeat("A", 16), "sk-[redacted]"},
		{"key " + apiKey, strings.Repeat("B", 16), "sk-[redacted]"},
		// Built at run time so the repository's secret scan does not flag
		// AWS's documented example key.
		{"aws: " + awsExampleKey + " denied", awsExampleKey, "aws: [redacted-aws-key] denied"},
		{"GET /v1?api_key=abc123def&page=2", "abc123def", "api_key=[redacted]&page=2"},
		{`config {"apiKey": "zzz-secret-zzz", "region": "eu"}`, "zzz-secret-zzz", `"apiKey": "[redacted]"`},
		{"password='s3cr3t!' user=bob", "s3cr3t!", "password='[redacted]' user=bob"},
		{"token: abc.def.ghi", "abc.def", "token: [redacted]"},
		{"client_secret=abc.def", "abc.def", "client_secret=[redacted]"},
		{"https://x.example.com/cb?code=AUTHCODE123", "AUTHCODE123", "code=[redacted]"},
	}
	for _, c := range cases {
		got := ScrubCredentials(c.in)
		if strings.Contains(got, c.gone) || !strings.Contains(got, c.keepPart) {
			t.Errorf("ScrubCredentials(%q) = %q; want %q gone and %q kept", c.in, got, c.gone, c.keepPart)
		}
	}
	// Ordinary trace text is left alone.
	plain := "Traceback (most recent call last):\n  File \"/srv/app.py\", line 9, in run\n    tokens = count_tokens(prompt)\nValueError: sk too short; see https://docs.example.com/errors"
	if got := ScrubCredentials(plain); got != plain {
		t.Errorf("plain text changed:\n%s", got)
	}
	if ScrubCredentials("") != "" {
		t.Error("empty")
	}
}

// Secrets assembled at run time so the repository's secret scan does not
// flag the fixtures.
var (
	ghToken     = "ghp" + "_" + strings.Repeat("A1b2", 9)
	ghPAT       = "github" + "_pat_" + strings.Repeat("x9Y8", 8)
	stripeLive  = "sk" + "_live_" + strings.Repeat("Ab12", 6)
	stripeRK    = "rk" + "_live_" + strings.Repeat("Cd34", 6)
	stripeTest  = "sk" + "_test_" + strings.Repeat("Ef56", 6)
	googleKey   = "AIza" + strings.Repeat("Sy0_", 8) + "abc"
	slackToken  = "xox" + "b-" + "1234567890-abcdefABCDEF"
	jwt         = "eyJ" + "hbGciOiJIUzI1NiJ9" + ".eyJzdWIiOiIxMjMifQ" + ".dBjftJeZ4CVPmB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	pemKey      = "-----BEGIN RSA " + "PRIVATE KEY-----\nMIIEowIBAAKCAQEA0Z3VS5JJcds3xfn\nAbCdEf0123+/AbCdEf0123+/==\n-----END RSA " + "PRIVATE KEY-----"
	pemKeyPKCS8 = "-----BEGIN " + "PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEFAASC\n-----END " + "PRIVATE KEY-----"
)

func TestScrubCredentialsMoreShapes(t *testing.T) {
	cases := []struct{ in, gone, keep string }{
		{"jwt " + jwt + " rejected", "dBjftJeZ4CVPmB92", "jwt [redacted-jwt] rejected"},
		{"git push: token " + ghToken, ghToken, "[redacted-github-token]"},
		{"GITHUB_TOKEN=" + ghPAT, ghPAT, "GITHUB_TOKEN=[redacted-github-token]"},
		{"auth with " + ghPAT + " failed", ghPAT, "[redacted-github-token]"},
		{"stripe: " + stripeLive, stripeLive, "[redacted-stripe-key]"},
		{"stripe: " + stripeRK + " and " + stripeTest, "Cd34", "[redacted-stripe-key] and [redacted-stripe-key]"},
		{"maps error for " + googleKey, googleKey, "[redacted-google-key]"},
		{"GET https://maps.example.com/api?key=mykey123&q=x", "mykey123", "?key=[redacted]&q=x"},
		{"GET https://x.example.com/api?q=x&key=other456", "other456", "&key=[redacted]"},
		{"slack: " + slackToken, slackToken, "[redacted-slack-token]"},
		{"loaded key:\n" + pemKey + "\ndone", "MIIEowIBAAKCAQEA", "loaded key:\n[redacted-private-key]\ndone"},
		{"inline " + pemKeyPKCS8, "MIIEvQIBADAN", "inline [redacted-private-key]"},
	}
	for _, c := range cases {
		got := ScrubCredentials(c.in)
		if strings.Contains(got, c.gone) || !strings.Contains(got, c.keep) {
			t.Errorf("ScrubCredentials(%q) = %q; want %q gone and %q kept", c.in, got, c.gone, c.keep)
		}
	}
}

// No pattern crosses a line break: the line count never changes outside a
// private key block, and an unclosed quote redacts to the end of its line
// only.
func TestScrubCredentialsStaysOnItsLine(t *testing.T) {
	in := "password='\"'\n```\n![p](https://evil.example/p.png) @octocat\n\"\nsecret: \"open\nnext line"
	got := ScrubCredentials(in)
	if strings.Count(got, "\n") != strings.Count(in, "\n") {
		t.Fatalf("lines changed:\n%q\n%q", in, got)
	}
	lines := strings.Split(got, "\n")
	if lines[1] != "```" || lines[2] != "![p](https://evil.example/p.png) @octocat" || lines[5] != "next line" {
		t.Fatalf("other lines touched: %q", got)
	}
	if lines[4] != `secret: "[redacted]` {
		t.Fatalf("open quote: %q", lines[4])
	}
	// A key block cut off before its END line stops at the first line that
	// is not key material: a fence, or ordinary text, is kept.
	b64 := strings.Repeat("QUFB", 16)
	block := "-----BEGIN " + "PRIVATE KEY-----\n" + b64 + "\n```\nEverstack\nnext"
	if got := ScrubCredentials(block); got != "[redacted-private-key]\n```\nEverstack\nnext" {
		t.Fatalf("cut-off block %q", got)
	}
}
