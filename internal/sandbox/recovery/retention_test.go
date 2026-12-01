package recovery

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	contextkeys "github.com/everstacklabs/everstack/internal/lib/context_keys"
	"github.com/everstacklabs/everstack/internal/retention"
	"github.com/jmoiron/sqlx"
)

func TestProtectedCaptureFailsBeforeContentAccess(t *testing.T) {
	for _, lookupFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "protected", true: "lookup-failure"}[lookupFailure], func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			retention.SetResolver(func(ctx context.Context) (bool, error) {
				if id := contextkeys.ExtractTenantID(ctx); id != "instance" {
					t.Fatalf("resolved %q instead of the persisted instance", id)
				}
				if lookupFailure {
					return false, errors.New("policy database unavailable")
				}
				return true, nil
			})
			t.Cleanup(func() { retention.SetResolver(nil) })
			op := &Operation{ID: "capture", TenantID: "organization", InstanceID: "instance", Epoch: 1, LeaseOwner: sql.NullString{String: "worker", Valid: true}}
			mock.ExpectBegin()
			mock.ExpectQuery("SELECT id FROM sandbox_checkpoint_operations").WithArgs(op.ID, op.TenantID, op.Epoch, op.LeaseOwner.String).
				WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(op.ID))
			mock.ExpectExec("UPDATE sandbox_checkpoint_operations SET state='failed'").WithArgs(op.ID, int64(0)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			// Nil content storage/exporter must remain untouched; only the
			// failed operation metadata and budget reservation are updated.
			w := &Worker{Repo: NewRepository(sqlx.NewDb(db, "sqlmock"))}
			if err := w.Process(retention.WithPolicy(t.Context(), false), op); !errors.Is(err, retention.ErrContentPersistence) {
				t.Fatalf("queued capture: %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
