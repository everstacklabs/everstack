package functions

import (
	"context"
	"database/sql"
	"encoding/base64"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

const (
	queryFunctionID = "11111111-1111-4111-8111-111111111111"
	queryExecution1 = "11111111-1111-4111-8111-111111111112"
	queryExecution2 = "11111111-1111-4111-8111-111111111113"
	queryExecution3 = "11111111-1111-4111-8111-111111111114"
)

var executionColumns = []string{
	"id", "function_id", "request_id", "tenant_id", "mode", "source",
	"started_at", "completed_at", "duration_ms", "success",
	"error_type", "error_message", "input_preview", "output_preview",
}

func TestNewListFunctionExecutionsQueryDefaultsAndClampsPageSize(t *testing.T) {
	defaultQuery, err := NewListFunctionExecutionsQuery("tenant-a", queryFunctionID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if defaultQuery.PageSize != 50 {
		t.Fatalf("default page size = %d", defaultQuery.PageSize)
	}
	clampedQuery, err := NewListFunctionExecutionsQuery("tenant-a", queryFunctionID, 201, "")
	if err != nil {
		t.Fatal(err)
	}
	if clampedQuery.PageSize != 200 {
		t.Fatalf("clamped page size = %d", clampedQuery.PageSize)
	}
}

func TestListFunctionExecutionsNewestFirstAndTokenRoundTrip(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	handler := NewListFunctionExecutionsQueryHandler(db)

	newest := time.Date(2026, 11, 13, 12, 3, 0, 0, time.UTC)
	middle := newest.Add(-time.Minute)
	oldest := middle.Add(-time.Minute)
	mock.ExpectQuery(`(?s)FROM function_executions.*WHERE tenant_id = \$1 AND function_id = \$2.*ORDER BY started_at DESC, id DESC LIMIT \$3`).
		WithArgs("tenant-a", queryFunctionID, 3).
		WillReturnRows(sqlmock.NewRows(executionColumns).
			AddRow(queryExecution3, queryFunctionID, "req-3", "tenant-a", "webhook", "api", newest, newest, 3, true, nil, nil, `{}`, `3`).
			AddRow(queryExecution2, queryFunctionID, "req-2", "tenant-a", "webhook", "api", middle, middle, 2, true, nil, nil, `{}`, `2`).
			AddRow(queryExecution1, queryFunctionID, "req-1", "tenant-a", "webhook", "api", oldest, oldest, 1, true, nil, nil, `{}`, `1`))

	firstQuery, err := NewListFunctionExecutionsQuery("tenant-a", queryFunctionID, 2, "")
	if err != nil {
		t.Fatal(err)
	}
	firstRaw, err := handler.Handle(context.Background(), firstQuery)
	if err != nil {
		t.Fatal(err)
	}
	first := firstRaw.(*ListFunctionExecutionsResult)
	if len(first.Executions) != 2 || first.Executions[0].ID != queryExecution3 || first.Executions[1].ID != queryExecution2 || first.NextPageToken == "" {
		t.Fatalf("first page = %+v", first)
	}

	secondQuery, err := NewListFunctionExecutionsQuery("tenant-a", queryFunctionID, 2, first.NextPageToken)
	if err != nil {
		t.Fatal(err)
	}
	if secondQuery.Cursor == nil || !secondQuery.Cursor.StartedAt.Equal(middle) || secondQuery.Cursor.ID != queryExecution2 {
		t.Fatalf("decoded cursor = %+v", secondQuery.Cursor)
	}
	mock.ExpectQuery(`(?s)FROM function_executions.*WHERE tenant_id = \$1 AND function_id = \$2.*\(started_at, id\) < \(\$3, \$4\).*ORDER BY started_at DESC, id DESC LIMIT \$5`).
		WithArgs("tenant-a", queryFunctionID, middle, queryExecution2, 3).
		WillReturnRows(sqlmock.NewRows(executionColumns).
			AddRow(queryExecution1, queryFunctionID, "req-1", "tenant-a", "webhook", "api", oldest, oldest, 1, true, nil, nil, `{}`, `1`))
	secondRaw, err := handler.Handle(context.Background(), secondQuery)
	if err != nil {
		t.Fatal(err)
	}
	second := secondRaw.(*ListFunctionExecutionsResult)
	if len(second.Executions) != 1 || second.Executions[0].ID != queryExecution1 || second.NextPageToken != "" {
		t.Fatalf("second page = %+v", second)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGetFunctionExecutionIsTenantScoped(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	handler := NewGetFunctionExecutionQueryHandler(db)
	mock.ExpectQuery(`(?s)FROM function_executions.*WHERE id = \$1 AND tenant_id = \$2`).
		WithArgs(queryExecution2, "tenant-a").
		WillReturnRows(sqlmock.NewRows(executionColumns))
	result, err := handler.Handle(context.Background(), NewGetFunctionExecutionQuery("tenant-a", queryExecution2))
	if err != nil {
		t.Fatal(err)
	}
	if result != nil {
		t.Fatalf("result = %+v, want nil", result)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGetFunctionExecutionMapsNoRows(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	db := sqlx.NewDb(rawDB, "sqlmock")
	handler := NewGetFunctionExecutionQueryHandler(db)
	mock.ExpectQuery(`(?s)FROM function_executions.*WHERE id = \$1 AND tenant_id = \$2`).
		WithArgs(queryExecution3, "tenant-a").
		WillReturnError(sql.ErrNoRows)
	result, err := handler.Handle(context.Background(), NewGetFunctionExecutionQuery("tenant-a", queryExecution3))
	if err != nil || result != nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}

func TestNewListFunctionExecutionsQueryRejectsMalformedCursorID(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString([]byte(`{"started_at":"2026-11-13T10:00:00Z","id":"not-a-uuid"}`))
	if _, err := NewListFunctionExecutionsQuery("tenant-a", queryFunctionID, 10, token); err == nil {
		t.Fatal("malformed cursor id was accepted")
	}
}

func TestGetFunctionExecutionRejectsMalformedIDBeforeSQL(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	handler := NewGetFunctionExecutionQueryHandler(sqlx.NewDb(rawDB, "sqlmock"))
	result, err := handler.Handle(context.Background(), NewGetFunctionExecutionQuery("tenant-a", "not-a-uuid"))
	if err != nil || result != nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestGetFunctionByIDRejectsMalformedIDBeforeSQL(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	handler := NewFunctionsQueryHandler(sqlx.NewDb(rawDB, "sqlmock"))
	result, err := handler.Handle(context.Background(), NewGetFunctionByIDQuery("not-a-uuid", "tenant-a"))
	if err != nil || result != nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
