package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/api/service/registry"
	"github.com/everstacklabs/everstack/internal/auth/deviceauth"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	_ "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/gorilla/mux"
	"github.com/jmoiron/sqlx"
)

func TestSandboxLoginThroughGateway(t *testing.T) {
	t.Setenv("EVS_ACCESS_ENTRY_MODE", "off")
	db, m, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tokens, err := deviceauth.NewTokenManager([]byte(strings.Repeat("k", 32)), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	tok, err := tokens.Issue(deviceauth.Identity{UserID: "user", OrganizationID: "org", InstanceID: "instance", ClientID: "evs-cli"})
	if err != nil {
		t.Fatal(err)
	}
	m.ExpectQuery("JOIN everstack.tenant_config").WithArgs("user", "org", "instance").WillReturnRows(sqlmock.NewRows([]string{"role", "user_id"}).AddRow("owner", "user"))
	m.ExpectQuery("user_credential_revocations").WillReturnRows(sqlmock.NewRows([]string{"revoked_at"}).AddRow(nil))
	m.ExpectQuery("FROM everstack.user_bans").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	services := registry.New()
	services.SetCLIDeviceTokenManager(tokens)
	services.SetCLIAuthorizationDB(sqlx.NewDb(db, "sqlmock"))
	services.SetEntryAuthorizationDB(nil)
	router := mux.NewRouter()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := NewAPI(ctx, 0, "localhost", nil, nil, router, services)
	if err != nil {
		t.Fatal(err)
	}
	err = a.grpcGatewayMux.HandlePath("POST", "/v1/sandbox", func(w http.ResponseWriter, r *http.Request, _ map[string]string) {
		if !contextkeys.IsDashboardUser(r.Context()) || contextkeys.GetTenantID(r.Context()) != "instance" {
			t.Fatal("missing login principal")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/sandbox", strings.NewReader(`{"name":"fair-hawk","template":"ubuntu"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	req = req.WithContext(contextkeys.WithRequestInstanceScope(ctx, contextkeys.RequestInstanceScope{OrganizationID: "org", InstanceID: "instance"}))
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 204 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if err := m.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
