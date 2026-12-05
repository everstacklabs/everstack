package serve

import (
	"bytes"
	"strings"
	"testing"
)

func TestPublicPreviewSigningKeyRefusesGuessableSecrets(t *testing.T) {
	strong := strings.Repeat("k", 40)
	for _, tc := range []struct {
		name      string
		dedicated []byte
		hash      string
	}{
		{"no secret", nil, ""},
		{"shipped placeholder", nil, "change-me-in-production-use-a-random-64-char-hex-string"},
		{"short hash secret", nil, "short"},
		{"short dedicated secret", []byte("short"), strong},
	} {
		if _, err := publicPreviewSigningKey(tc.dedicated, tc.hash); err == nil {
			t.Errorf("%s: expected refusal", tc.name)
		}
	}
	derived, err := publicPreviewSigningKey(nil, strong)
	if err != nil || len(derived) != 32 || bytes.Contains(derived, []byte(strong)) {
		t.Fatalf("expected a derived 32-byte key, got err=%v", err)
	}
	again, _ := publicPreviewSigningKey(nil, strong)
	if !bytes.Equal(derived, again) {
		t.Fatal("replicas must derive the same key")
	}
	dedicated := []byte(strings.Repeat("d", 40))
	if got, err := publicPreviewSigningKey(dedicated, ""); err != nil || !bytes.Equal(got, dedicated) {
		t.Fatal("a strong dedicated secret must be used as is")
	}
}
