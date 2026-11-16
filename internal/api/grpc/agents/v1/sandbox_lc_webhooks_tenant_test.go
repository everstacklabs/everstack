package v1

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/sandbox/lcwebhooks"
)

func TestListLCWebhookDeliveriesRequiresOwnedEndpoint(t *testing.T) {
	endpointQuery := regexp.QuoteMeta(`SELECT * FROM sandbox_lifecycle_webhook_endpoints WHERE id = $1 AND tenant_id = $2`)

	t.Run("foreign endpoint is not found before deliveries are read", func(t *testing.T) {
		rawDB, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New: %v", err)
		}
		defer rawDB.Close()
		s := &Server{lcWebhookRepo: lcwebhooks.NewRepository(sqlx.NewDb(rawDB, "sqlmock"))}
		mock.ExpectQuery(endpointQuery).
			WithArgs("webhook-1", "tenant-b").
			WillReturnRows(sqlmock.NewRows([]string{"id"}))

		req := httptest.NewRequest(http.MethodGet, "/v1/sandbox-webhooks/webhook-1/deliveries", nil)
		req = req.WithContext(sessionPrincipal("tenant-b"))
		req = mux.SetURLVars(req, map[string]string{"webhook_id": "webhook-1"})
		recorder := httptest.NewRecorder()
		s.HandleListLCWebhookDeliveries(recorder, req)

		if recorder.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("SQL expectations: %v", err)
		}
	})

	t.Run("owner reads deliveries", func(t *testing.T) {
		rawDB, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("sqlmock.New: %v", err)
		}
		defer rawDB.Close()
		s := &Server{lcWebhookRepo: lcwebhooks.NewRepository(sqlx.NewDb(rawDB, "sqlmock"))}
		now := time.Now().UTC()
		mock.ExpectQuery(endpointQuery).
			WithArgs("webhook-1", ownerTenant).
			WillReturnRows(sqlmock.NewRows([]string{"id", "tenant_id", "url", "events", "secret", "enabled", "created_at", "updated_at"}).
				AddRow("webhook-1", ownerTenant, "https://example.invalid", []byte(`["sandbox.started"]`), "secret", true, now, now))
		mock.ExpectQuery(regexp.QuoteMeta(`
		SELECT * FROM sandbox_lifecycle_webhook_deliveries
		WHERE endpoint_id = $1 AND tenant_id = $2
		ORDER BY created_at DESC LIMIT 100`)).
			WithArgs("webhook-1", ownerTenant).
			WillReturnRows(sqlmock.NewRows([]string{"id", "endpoint_id", "tenant_id", "event", "payload", "status_code", "error", "duration_ms", "created_at"}))

		req := httptest.NewRequest(http.MethodGet, "/v1/sandbox-webhooks/webhook-1/deliveries", nil)
		req = req.WithContext(sessionPrincipal(ownerTenant))
		req = mux.SetURLVars(req, map[string]string{"webhook_id": "webhook-1"})
		recorder := httptest.NewRecorder()
		s.HandleListLCWebhookDeliveries(recorder, req)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusOK, recorder.Body.String())
		}
		var response struct {
			Total int `json:"total"`
		}
		if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if response.Total != 0 {
			t.Fatalf("total = %d, want 0", response.Total)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("SQL expectations: %v", err)
		}
	})
}
