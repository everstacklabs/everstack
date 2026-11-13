package functions

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

var executionColumns = []string{
	"id", "function_id", "request_id", "tenant_id", "mode", "source",
	"started_at", "completed_at", "duration_ms", "success",
	"error_type", "error_message", "input_preview", "output_preview",
}

func TestNewListFunctionExecutionsQueryDefaultsAndClampsPageSize(t *testing.T) {
	defaultQuery, err := NewListFunctionExecutionsQuery("tenant-a", "fn-a", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if defaultQuery.PageSize != 50 {
		t.Fatalf("default page size = %d", defaultQuery.PageSize)
	}
	clampedQuery, err := NewListFunctionExecutionsQuery("tenant-a", "fn-a", 201, "")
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
		WithArgs("tenant-a", "fn-a", 3).
		WillReturnRows(sqlmock.NewRows(executionColumns).
			AddRow("exec-3", "fn-a", "req-3", "tenant-a", "webhook", "api", newest, newest, 3, true, nil, nil, `{}`, `3`).
			AddRow("exec-2", "fn-a", "req-2", "tenant-a", "webhook", "api", middle, middle, 2, true, nil, nil, `{}`, `2`).
			AddRow("exec-1", "fn-a", "req-1", "tenant-a", "webhook", "api", oldest, oldest, 1, true, nil, nil, `{}`, `1`))

	firstQuery, err := NewListFunctionExecutionsQuery("tenant-a", "fn-a", 2, "")
	if err != nil {
		t.Fatal(err)
	}
	firstRaw, err := handler.Handle(context.Background(), firstQuery)
	if err != nil {
		t.Fatal(err)
	}
	first := firstRaw.(*ListFunctionExecutionsResult)
	if len(first.Executions) != 2 || first.Executions[0].ID != "exec-3" || first.Executions[1].ID != "exec-2" || first.NextPageToken == "" {
		t.Fatalf("first page = %+v", first)
	}

	secondQuery, err := NewListFunctionExecutionsQuery("tenant-a", "fn-a", 2, first.NextPageToken)
	if err != nil {
		t.Fatal(err)
	}
	if secondQuery.Cursor == nil || !secondQuery.Cursor.StartedAt.Equal(middle) || secondQuery.Cursor.ID != "exec-2" {
		t.Fatalf("decoded cursor = %+v", secondQuery.Cursor)
	}
	mock.ExpectQuery(`(?s)FROM function_executions.*WHERE tenant_id = \$1 AND function_id = \$2.*\(started_at, id\) < \(\$3, \$4\).*ORDER BY started_at DESC, id DESC LIMIT \$5`).
		WithArgs("tenant-a", "fn-a", middle, "exec-2", 3).
		WillReturnRows(sqlmock.NewRows(executionColumns).
			AddRow("exec-1", "fn-a", "req-1", "tenant-a", "webhook", "api", oldest, oldest, 1, true, nil, nil, `{}`, `1`))
	secondRaw, err := handler.Handle(context.Background(), secondQuery)
	if err != nil {
		t.Fatal(err)
	}
	second := secondRaw.(*ListFunctionExecutionsResult)
	if len(second.Executions) != 1 || second.Executions[0].ID != "exec-1" || second.NextPageToken != "" {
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
		WithArgs("exec-b", "tenant-a").
		WillReturnRows(sqlmock.NewRows(executionColumns))
	result, err := handler.Handle(context.Background(), NewGetFunctionExecutionQuery("tenant-a", "exec-b"))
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
		WithArgs("missing", "tenant-a").
		WillReturnError(sql.ErrNoRows)
	result, err := handler.Handle(context.Background(), NewGetFunctionExecutionQuery("tenant-a", "missing"))
	if err != nil || result != nil {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
}
