package trigger

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// The signing key published to callers must be what verifyHMAC checks against.
func TestWebhookSigningKeyRoundTrip(t *testing.T) {
	raw, stored := GenerateWebhookSecret()
	if WebhookSigningKey(raw) != stored {
		t.Fatal("signing key differs from the stored hash")
	}
	body := []byte(`{"hello":"world"}`)
	mac := hmac.New(sha256.New, []byte(WebhookSigningKey(raw)))
	mac.Write(body)
	if !verifyHMAC(stored, body, "sha256="+hex.EncodeToString(mac.Sum(nil))) {
		t.Fatal("signature keyed with WebhookSigningKey rejected")
	}
	raw2 := hmac.New(sha256.New, []byte(raw))
	raw2.Write(body)
	if verifyHMAC(stored, body, "sha256="+hex.EncodeToString(raw2.Sum(nil))) {
		t.Fatal("signature keyed with the raw secret must not verify")
	}
}
