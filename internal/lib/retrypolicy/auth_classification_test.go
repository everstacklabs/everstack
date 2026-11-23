package retrypolicy

import (
	"errors"
	"testing"
)

// A Cohere 400 or 429 is not an authentication failure. Classifying it as
// one sent every Cohere error through up to 10 key rotations, marking good
// keys failed. Untyped text is classified only on explicit 401/403 markers.
func TestAuthClassificationIgnoresProviderPrefixAndBareNumbers(t *testing.T) {
	cases := []struct {
		err  error
		auth bool
	}{
		// The Cohere adapter's untyped error text.
		{errors.New(`cohere error: {"message":"You are using a Trial key, which is limited to 10 API calls / minute"}`), false},
		{errors.New(`cohere error: {"message":"invalid request: message must be at least 1 token long"}`), false},
		// A typed Cohere 429 and 400.
		{statusErr{429, `cohere error: too many requests`}, false},
		{statusErr{400, `cohere error: bad request`}, false},
		// Numbers that merely contain 401/403.
		{errors.New("prompt is 14013 tokens, limit 4010"), false},
		{errors.New("request 4031 failed upstream with a 500"), false},
		// Explicit markers still classify untyped errors.
		{errors.New(`cohere error: {"message":"invalid api token"}`), true},
		{errors.New("anthropic returned 401: invalid x-api-key"), true},
		{errors.New("upstream status code: 403"), true},
		{errors.New("HTTP 401 Unauthorized"), true},
		{errors.New("403 Forbidden"), true},
	}
	for _, tc := range cases {
		if got := IsAuthenticationError(tc.err); got != tc.auth {
			t.Errorf("IsAuthenticationError(%q) = %v, want %v", tc.err, got, tc.auth)
		}
	}
}
