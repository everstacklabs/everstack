package v1

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"

	"github.com/everstacklabs/everstack/internal/providers/httpclient"
	"github.com/everstacklabs/everstack/internal/sandbox/lcwebhooks"
)

func TestCreateLCWebhookValidatesURL(t *testing.T) {
	invalid := []string{
		"ftp://hooks.customer.example/",
		"https:///nohost",
		"hooks.customer.example/no-scheme",
		" https://hooks.customer.example/",
	}
	managedOnly := []string{
		"https://user:pw@hooks.customer.example/",

		"http://127.0.0.1:8080/hook",
		"http://10.43.0.1/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]/hook",
		"http://[::ffff:10.0.0.1]/hook",
		"http://localhost:8080/hook",
	}
	for _, managed := range []bool{true, false} {
		restore := httpclient.SetPublicEndpointsForTest(managed)
		bad := invalid
		if managed {
			bad = append(append([]string{}, invalid...), managedOnly...)
		}
		for _, url := range bad {
			rawDB, mock, err := sqlmock.New()
			if err != nil {
				t.Fatalf("sqlmock.New: %v", err)
			}
			s := &Server{lcWebhookRepo: lcwebhooks.NewRepository(sqlx.NewDb(rawDB, "sqlmock"))}
			body, _ := json.Marshal(map[string]interface{}{"url": url, "events": []string{"sandbox.started"}})
			req := httptest.NewRequest(http.MethodPost, "/v1/sandbox-webhooks", bytes.NewReader(body)).WithContext(sessionPrincipal(ownerTenant))
			rec := httptest.NewRecorder()
			s.HandleCreateLCWebhook(rec, req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "url: invalid destination URL") {
				t.Errorf("managed=%v create %q: status %d body %s, want 400", managed, url, rec.Code, rec.Body.String())
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Errorf("create %q touched the database: %v", url, err)
			}
			_ = rawDB.Close()
		}
		restore()
	}
}
