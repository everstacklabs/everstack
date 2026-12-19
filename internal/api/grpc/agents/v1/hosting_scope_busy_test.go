package v1

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// The two 429s carry their own codes, and keep the message and Retry-After
// an older console reads.
func TestScopeBusyCodes(t *testing.T) {
	for _, c := range []struct {
		err                       error
		code, message, retryAfter string
	}{
		{errLogBusy, "history_busy", "History busy.", "2"},
		{errScopeStreams, "too_many_streams", scopeStreamsMessage, "15"},
	} {
		w := httptest.NewRecorder()
		writeScopeError(w, c.err)
		require.Equal(t, http.StatusTooManyRequests, w.Code)
		require.Equal(t, c.retryAfter, w.Header().Get("Retry-After"))
		require.Equal(t, "application/json", w.Header().Get("Content-Type"))
		require.JSONEq(t, `{"code":"`+c.code+`","error":"`+c.message+`"}`, w.Body.String())
	}
}
