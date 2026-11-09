package apikey

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"github.com/jmoiron/sqlx"
)

func TestLookupDefaultDeny(t *testing.T) {
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	handler := NewApiKeyByHashQueryHandler(sqlx.NewDb(raw, "sqlmock"))
	for _, surfaces := range []interface{}{nil, "{}", "{mcp}", "{inference,mcp,telemetry,a2a}"} {
		for _, surface := range []apikey.Surface{"", apikey.SurfaceMCP, apikey.SurfaceInference, apikey.SurfaceTelemetry, apikey.SurfaceA2A, "admin"} {
			for _, enforces := range []bool{false, true} {
				q := NewGetApiKeyByHashQuery("digest", "", "")
				q.Surface = surface
				q.CallerEnforces = enforces
				mock.ExpectQuery("SELECT .* surfaces, .* FROM api_keys WHERE hash").WithArgs("digest").WillReturnRows(sqlmock.NewRows([]string{"id", "surfaces"}).AddRow("key", surfaces))
				result, err := handler.Handle(context.Background(), q)
				if err != nil {
					t.Fatal(err)
				}
				allowed := surfaces == nil || enforces || surfaces == "{mcp}" && surface == apikey.SurfaceMCP || surfaces == "{inference,mcp,telemetry,a2a}" && apikey.ValidSurface(surface)
				if (result != nil) != allowed {
					t.Fatalf("set=%v surface=%q callerEnforces=%v got=%v", surfaces, surface, enforces, result != nil)
				}
			}
		}
	}
	if err = mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestListExcludesBotKeysInSQL(t *testing.T) {
	raw, mock, _ := sqlmock.New()
	defer raw.Close()
	db := sqlx.NewDb(raw, "sqlmock")
	q := NewListApiKeysQuery("", "tenant", "", "", "")
	q.ExcludeSurfaceLimited = true
	mock.ExpectQuery(regexp.QuoteMeta("FROM api_keys WHERE COALESCE(revoked, FALSE) = FALSE AND surfaces IS NULL AND org_id = $1 ORDER BY created_at DESC")).WithArgs("tenant").WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow("ordinary", time.Now()))
	if _, err := NewListApiKeysQueryHandler(db).Handle(context.Background(), q); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
