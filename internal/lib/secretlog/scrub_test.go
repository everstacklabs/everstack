package secretlog

import (
	"strings"
	"testing"
)

var awsExampleKey = "AKIA" + "IOSFODNN7EXAMPLE"

func TestScrubCredentials(t *testing.T) {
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
