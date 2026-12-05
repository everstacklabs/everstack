package logs

import (
	"context"
	"database/sql/driver"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/database"
	"github.com/everstacklabs/everstack/internal/query"
	"github.com/everstacklabs/everstack/internal/query/handlers/logtenant"
	"github.com/jmoiron/sqlx"
)

func TestListLogsBindsBothTenantKeys(t *testing.T) {
	for _, hasTo := range []bool{false, true} {
		t.Run(map[bool]string{false: "open window", true: "closed window"}[hasTo], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			h := NewLogsQueryHandler(sqlx.NewDb(db, "sqlmock"), nil)
			from := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
			to := time.Time{}
			args := []driver.Value{"custom.key", from.Format("2006-01-02 15:04:05")}
			if hasTo {
				to = from.Add(time.Hour)
				args = append(args, to.Format("2006-01-02 15:04:05"))
			}
			args = append(args, "tenant-a", "tenant-a", 100, 0)
			clause, _ := logtenant.Predicate("tenant-a")
			mock.ExpectQuery(regexp.QuoteMeta("AND " + clause)).WithArgs(args...).WillReturnRows(sqlmock.NewRows([]string{"correlation_id"}))
			q := NewListLogsQuery(from, to, "", "")
			q.CustomAttrColumns = []CustomAttrColumn{{Key: "custom", Ref: "custom.key"}}
			if _, err := h.Handle(database.WithTenantSchema(context.Background(), "tenant-a"), q); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFunctionLogJoinBindsBothTenantKeys(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := NewLogsQueryHandler(sqlx.NewDb(db, "sqlmock"), nil)
	from := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	to := from.Add(time.Hour)
	clause, _ := logtenant.Predicate("tenant-a")
	mock.ExpectQuery(regexp.QuoteMeta("AND "+clause)).WithArgs(from.Format("2006-01-02 15:04:05"), to.Format("2006-01-02 15:04:05"), "tenant-a", "tenant-a", "request-1", "request-2").WillReturnRows(sqlmock.NewRows([]string{"correlation_id", "payload"}))
	if _, err := h.fetchFunctionExecutions(database.WithTenantSchema(context.Background(), "tenant-a"), []string{"request-1", "request-2"}, from, to); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestLogsWithoutTenantReturnNothing(t *testing.T) {
	h := NewLogsQueryHandler(nil, nil)
	result, err := h.Handle(context.Background(), NewListLogsQuery(time.Now(), time.Time{}, "", ""))
	if err != nil || len(result.([]query.RequestLogReadModel)) != 0 {
		t.Fatalf("result = %v, err = %v", result, err)
	}
	executions, err := h.fetchFunctionExecutions(context.Background(), []string{"request-1"}, time.Now(), time.Now())
	if err != nil || len(executions) != 0 {
		t.Fatalf("executions = %v, err = %v", executions, err)
	}
}
