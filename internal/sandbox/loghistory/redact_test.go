package loghistory

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestEnvironmentRedactor(t *testing.T) {
	redact := EnvironmentRedactor(map[string]string{
		"DEBUG":          "1",
		"NODE_ENV":       "production",
		"OPENAI_API_KEY": "sk-proj-abcdefghijklmnopqrstuv",
		"PASSWORD":       "hunter2",
		"DB_PASS":        "1234",
		"FALLBACK_TOKEN": "abc",
		"MISC":           "a9GvT2pQ",
		"SHORT":          "a9GvT2p",
		"MIXED":          "aGv-Type",
		"PUBLIC_URL":     "https://example.test:3010",
		"SERVICE_URL":    "https://u:p@example.test",
		"MULTILINE_KEY":  "top\r\nopaque-part\r\nbottom",
	}, map[string]string{
		"WEBHOOK_METHOD": "POST",
		"WEBHOOK_BODY":   "production\nRequestBody123",
		"webhook_token":  "spoofedKey123",
	})
	for _, tc := range []struct{ input, want string }{
		{"2026-12-13 service started in production on port 3010", "2026-12-13 service started in production on port 3010"},
		{"POST RequestBody123 spoofedKey123", "POST RequestBody123 spoofedKey123"},
		{"sk-proj-abcdefghijklmnopqrstuv hunter2 1234", "[REDACTED] [REDACTED] [REDACTED]"},
		{"abc a9GvT2pQ a9GvT2p aGv-Type", "abc [REDACTED] a9GvT2p [REDACTED]"},
		{"https://example.test:3010 https://u:p@example.test", "https://example.test:3010 [REDACTED]"},
		{"top\r\nopaque-part\r\nbottom", "[REDACTED]"},
		{"top opaque-part bottom", "top [REDACTED] bottom"},
	} {
		if got := redact(tc.input); got != tc.want {
			t.Errorf("redact(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func curlHeader(value string) string {
	return "curl -H 'Authorization: " + value + "'"
}

func TestRedactString(t *testing.T) {
	encode := base64.RawURLEncoding.EncodeToString
	header := encode([]byte(`{"alg":"HS256"}`))
	jwt := header + "." + encode([]byte(`{"sub":"1234567890"}`)) + "." + strings.Repeat("a", 43)
	bearer := "abcdefghijklmnop123"
	password := "curl-pass"
	basic := "test-user:" + password
	pgpBlock := strings.Join([]string{"-----BEGIN " + "PGP PRIVATE KEY BLOCK-----", "pgp-body", "-----END PGP PRIVATE KEY BLOCK-----", "done"}, "\n")
	awsKey := "AKIA" + strings.Repeat("A", 16)
	privateKey := "-----BEGIN " + "PRIVATE KEY-----\ntest-key-body\n-----END PRIVATE KEY-----"
	cases := []struct {
		name, in   string
		gone, kept []string
	}{
		{"bearer header", `curl -H "Authorization: Bearer ` + bearer + `" https://api.example.com`, []string{bearer}, []string{"Authorization", "https://api.example.com"}},
		{"git url creds", "git clone https://x-access-token:ghs_abcdefghijklmnopqrstuvwx@github.com/org/repo.git", []string{"ghs_abcdefghijklmnopqrstuvwx"}, []string{"github.com/org/repo.git"}},
		{"key value", "export OPENAI_API_KEY=sk-proj-abcdefghijklmnopqrstuv", []string{"sk-proj-abcdefghijklmnopqrstuv"}, []string{"OPENAI_API_KEY="}},
		{"password flag", "psql --password hunter22 -h db", []string{"hunter22"}, []string{"psql", "-h db"}},
		{"aws key", "aws configure set aws_access_key_id " + awsKey, []string{awsKey}, []string{"aws configure"}},
		{"anthropic key", "key is sk-ant-api03-abcdefghijklmnopqrst done", []string{"sk-ant-api03-abcdefghijklmnopqrst"}, []string{"key is", "done"}},
		{"jwt", "token " + jwt, []string{header}, []string{"token"}},
		{"everstack key", "EVS key evs_live_abcdefghijklmnopqrstuv", []string{"evs_live_abcdefghijklmnopqrstuv"}, nil},
		{"short numeric password", "password=1234", []string{"1234"}, []string{"password="}},
		{"quoted secret", `"license_key": "test credential with spaces"`, []string{"test credential", "with spaces"}, []string{`"license_key": "`}},
		{"multiline key", "TOKEN=12 " + privateKey, []string{"test-key-body", "TOKEN=12"}, nil},
		{"secret key", "SECRET_KEY=secret-value STRIPE_SECRET_KEY=stripe-value SECRET_KEY_BASE=base-value ENCRYPTION_KEY=encryption-value DB_PASS=db-value", []string{"secret-value", "stripe-value", "base-value", "encryption-value", "db-value"}, nil},
		{"exported Stripe key", `export STRIPE_KEY="rk_live_example"`, []string{"rk_live_example"}, []string{"STRIPE_KEY="}},
		{"Stripe key shapes", "sk_live_example sk_test_example rk_live_example rk_test_example whsec_example pk_live_example", []string{"sk_live_example", "sk_test_example", "rk_live_example", "rk_test_example", "whsec_example"}, []string{"pk_live_example"}},
		{"accepted over-redaction", "primary_key=primary-value cache_key=cache-value token_count=count-value password_min_length=length-value", []string{"primary-value", "cache-value", "count-value", "length-value"}, nil},
		{"JSON authorization", `{"Authorization":"raw-auth-value","path":"/health"}`, []string{"raw-auth-value"}, []string{`"/health"`}},
		{"raw authorization", "Authorization: raw-auth-value", []string{"raw-auth-value"}, []string{"Authorization:"}},
		{"token authorization", curlHeader("Token token-auth-value") + " https://example.com", []string{"token-auth-value"}, []string{"https://example.com"}},
		{"cookies", "Cookie: session=cookie-value; tracking=tracking-value\nSet-Cookie: sid=set-cookie-value; Path=/", []string{"cookie-value", "tracking-value", "set-cookie-value"}, []string{"Cookie:", "Set-Cookie:"}},
		{"curl basic auth", `curl -u '` + basic + `' https://example.com`, []string{password}, []string{"https://example.com"}},
		{"mysql short passwords", `mysql -p spaced-pass -h example.com; mysqldump -pattached-pass testdb; mariadb -p"quoted-pass" testdb`, []string{"spaced-pass", "attached-pass", "quoted-pass"}, []string{"-h example.com", "testdb"}},
		{"escaped JSON password", `{"event":"{\"password\":\"embedded-value\"}"}`, []string{"embedded-value"}, []string{`{\"password\":`}},
		{"netrc password", "machine example.com login example-user password netrc-value", []string{"netrc-value"}, []string{"machine example.com"}},
		{"default netrc password", "default login example-user password netrc-default-value", []string{"netrc-default-value"}, []string{"default login"}},
		{"signed query params", "https://example.com/?X-Amz-Signature=aws-signature&sig=generic-signature&next=kept", []string{"aws-signature", "generic-signature"}, []string{"&next=kept"}},
		{"raw query params", "sig=query-value&ok=true", []string{"query-value"}, []string{"&ok=true"}},
		{"Slack webhook", "POST https://hooks.slack.com/services/T000/B000/webhook-value done", []string{"webhook-value"}, []string{"POST", "done"}},
		{"PGP key block", pgpBlock, []string{"pgp-body"}, []string{"done"}},
		{"unrelated words", `Author: Jane, tests passed: 12, total_tokens: 512, "key": "value", max_tokens=100, monkey=banana`, nil, []string{`Author: Jane, tests passed: 12, total_tokens: 512, "key": "value", max_tokens=100, monkey=banana`}},

		{"plain output kept", "total_tokens=512 tokens used, build succeeded in 3.2s", nil, []string{"total_tokens=512", "build succeeded"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := RedactString(tc.in)
			for _, g := range tc.gone {
				if strings.Contains(out, g) {
					t.Fatalf("secret %q survived: %q", g, out)
				}
			}
			for _, k := range tc.kept {
				if !strings.Contains(out, k) {
					t.Fatalf("lost %q: %q", k, out)
				}
			}
		})
	}
}

func TestRedactorPEMBlockAcrossLines(t *testing.T) {
	r := &Redactor{}
	lines := []string{
		"writing key:",
		"-----BEGIN " + "OPENSSH PRIVATE KEY-----",
		"b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW",
		"QyNTUxOQAAACD3vR3m6n1j",
		"-----END OPENSSH PRIVATE KEY-----",
		"done",
	}
	var out []string
	for _, l := range lines {
		out = append(out, r.Line(l))
	}
	if out[0] != "writing key:" || out[5] != "done" {
		t.Fatalf("lines around the key changed: %q", out)
	}
	for _, l := range out[1:5] {
		if strings.Contains(l, "b3BlbnNzaC") || strings.Contains(l, "QyNTUxOQ") {
			t.Fatalf("key material survived: %q", out)
		}
	}
}

func TestRedactQuotedValuesAndArgumentBoundaries(t *testing.T) {
	cases := []struct{ name, input, want string }{
		{"JSON escaped quote", `{"password":"ab\"cdSECRET","status":"ok"}`, `{"password":"[REDACTED]","status":"ok"}`},
		{"JSON escaped backslash", `{"password":"ab\\","status":"ok"}`, `{"password":"[REDACTED]","status":"ok"}`},
		{"shell single quote", "run --password 'a b c' --verbose", "run --password '[REDACTED]' --verbose"},
		{"shell short flag", "run -p\"x y\" next", "run -p\"[REDACTED]\" next"},
		{"shell assignment", `PASSWORD="ab\"cdSECRET" cmd`, `PASSWORD="[REDACTED]" cmd`},
		{"shell single quote is literal", `PASSWORD='a\' cmd`, "PASSWORD='[REDACTED]' cmd"},
		{"shell concatenated segments", `run --password 'first'\''last SECRET' next`, "run --password '[REDACTED]' next"},
		{"shell escaped space", `run --password first\ second next`, "run --password [REDACTED] next"},
		{"multiline shell argument", "run --password 'first\nlast SECRET' next", "run --password '[REDACTED]' next"},
		{"unfinished quote", `run --password "first SECRET`, `run --password "[REDACTED]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactString(tc.input); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
