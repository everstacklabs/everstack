package v1

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/everstacklabs/everstack/internal/hosting/projects"
	"github.com/stretchr/testify/require"
)

func TestHostingRemovalConflict(t *testing.T) {
	w := httptest.NewRecorder()
	err := &projects.Conflict{Code: "settings_pending", Message: "Wait for the deployment."}
	writeHostingError(w, fmt.Errorf("internal details: %w", err))
	require.Equal(t, http.StatusConflict, w.Code)
	require.Equal(t, "application/json", w.Header().Get("Content-Type"))
	require.JSONEq(t, `{"code":"settings_pending","error":"Wait for the deployment."}`, w.Body.String())
	w = httptest.NewRecorder()
	writeHostingError(w, errors.New("internal details"))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.NotContains(t, w.Body.String(), "internal details")
}
