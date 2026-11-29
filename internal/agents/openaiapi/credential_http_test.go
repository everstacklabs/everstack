package openaiapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCredentialConflictReturnsHTTP409(t *testing.T) {
	w := httptest.NewRecorder()
	writeError(w, ErrConnectionChanged)
	if w.Code != http.StatusConflict {
		t.Fatalf("credential conflict status = %d, want 409", w.Code)
	}
}
