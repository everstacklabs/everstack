package loghistory

import (
	"strings"
	"testing"
)

func TestRedactString(t *testing.T) {
	awsKey := "AKIA" + strings.Repeat("A", 16)
	privateKey := "-----BEGIN " + "PRIVATE KEY-----\ntest-key-body\n-----END PRIVATE KEY-----"
	cases := []struct {
		name, in   string
		gone, kept []string
	}{
		{"git url creds", "git clone https://x-access-token:ghs_abcdefghijklmnopqrstuvwx@github.com/org/repo.git", []string{"ghs_abcdefghijklmnopqrstuvwx"}, []string{"github.com/org/repo.git"}},
		{"key value", "export OPENAI_API_KEY=sk-proj-abcdefghijklmnopqrstuv", []string{"sk-proj-abcdefghijklmnopqrstuv"}, []string{"OPENAI_API_KEY="}},
		{"password flag", "psql --password hunter22 -h db", []string{"hunter22"}, []string{"psql", "-h db"}},
		{"aws key", "aws configure set aws_access_key_id " + awsKey, []string{awsKey}, []string{"aws configure"}},
		{"anthropic key", "key is sk-ant-api03-abcdefghijklmnopqrst done", []string{"sk-ant-api03-abcdefghijklmnopqrst"}, []string{"key is", "done"}},
		{"everstack key", "EVS key evs_live_abcdefghijklmnopqrstuv", []string{"evs_live_abcdefghijklmnopqrstuv"}, nil},
		{"short numeric password", "password=1234", []string{"1234"}, []string{"password="}},
		{"quoted secret", `"license_key": "test credential with spaces"`, []string{"test credential", "with spaces"}, []string{`"license_key": "`}},
		{"multiline key", "TOKEN=12 " + privateKey, []string{"test-key-body", "TOKEN=12"}, nil},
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
