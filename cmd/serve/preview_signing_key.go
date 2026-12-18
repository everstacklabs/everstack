package serve

import (
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"strings"
)

var errWeakPreviewSecret = errors.New("public sandbox previews require EVS_SANDBOX_PREVIEW_TOKEN_SECRET or EVS_API_KEY_HASH_SECRET to be an independent secret of at least 32 bytes")

// publicPreviewSigningKey returns the key every replica uses to sign public
// preview tokens. Anyone who knows it can mint a token for any sandbox, so
// shipped placeholders and short values are refused rather than derived from.
func publicPreviewSigningKey(dedicated []byte, hashSecret string) ([]byte, error) {
	if len(dedicated) > 0 {
		if weakPreviewSecret(string(dedicated)) {
			return nil, errWeakPreviewSecret
		}
		return dedicated, nil
	}
	if weakPreviewSecret(hashSecret) {
		return nil, errWeakPreviewSecret
	}
	// Purpose-bound so a preview key never doubles as the API key hash secret.
	mac := hmac.New(sha256.New, []byte(hashSecret))
	mac.Write([]byte("everstack/sandbox-preview/v1"))
	return mac.Sum(nil), nil
}

func weakPreviewSecret(secret string) bool {
	secret = strings.TrimSpace(secret)
	return len(secret) < 32 || strings.Contains(secret, "change-me") || strings.Contains(secret, "${") || strings.HasPrefix(secret, "<")
}
