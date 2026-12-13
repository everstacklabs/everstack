package datasets

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/everstacklabs/everstack/internal/commands"
	"github.com/jmoiron/sqlx"
)

// Update, delete, cancel and child-create commands must refuse a target id
// that does not belong to the caller's tenant, before any event is emitted,
// and report it as ErrNotFound.
func TestCommandsRejectRowsOfAnotherTenant(t *testing.T) {
	cases := []struct {
		table string
		cmd   commands.Command
		eval  bool
	}{
		{"datasets", NewUpdateDatasetCommand("foreign", "tenant-1", "u", ""), false},
		{"datasets", NewDeleteDatasetCommand("foreign", "tenant-1", "u", ""), false},
		{"datasets", NewCreateDatasetItemCommand("tenant-1", "foreign", "u", "", map[string]interface{}{"q": 1}, nil, nil, "", ""), false},
		{"dataset_items", NewUpdateDatasetItemCommand("foreign", "tenant-1", "u", ""), false},
		{"dataset_items", NewDeleteDatasetItemCommand("foreign", "tenant-1", "u", ""), false},
		{"score_configs", NewUpdateScoreConfigCommand("foreign", "tenant-1", "u", ""), false},
		{"score_configs", NewDeleteScoreConfigCommand("foreign", "tenant-1", "u", ""), false},
		{"eval_runs", NewCancelEvalRunCommand("foreign", "tenant-1", "u", ""), true},
		{"eval_runs", NewDeleteEvalRunCommand("foreign", "tenant-1", "u", ""), true},
		{"datasets", NewCreateEvalRunCommand("tenant-1", "foreign", "run", "", "model", "m", "u", "", nil, nil, ""), true},
	}
	for _, tc := range cases {
		raw, mock, err := sqlmock.New()
		if err != nil {
			t.Fatal(err)
		}
		db := sqlx.NewDb(raw, "sqlmock")
		mock.ExpectQuery(`SELECT EXISTS \(SELECT 1 FROM ` + tc.table + ` WHERE id = \$1 AND tenant_id = \$2\)`).
			WithArgs("foreign", "tenant-1").
			WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))

		var handler commands.CommandHandler = NewDatasetsCommandHandler(db)
		if tc.eval {
			handler = NewEvalCommandHandler(db)
		}
		events, herr := handler.Handle(context.Background(), tc.cmd)
		if !errors.Is(herr, ErrNotFound) || len(events) != 0 {
			t.Errorf("%T: events=%d err=%v, want ErrNotFound and no events", tc.cmd, len(events), herr)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Errorf("%T: %v", tc.cmd, err)
		}
		_ = db.Close()
	}
}
