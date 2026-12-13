package annotations

import (
	"testing"

	"github.com/everstacklabs/everstack/internal/database/migrations/schemaguard"
)

func TestReadModelColumnsMatchStructsAndSchema(t *testing.T) {
	dir, err := schemaguard.RepoPostgresDir()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := schemaguard.LoadPostgres(dir)
	if err != nil {
		t.Fatal(err)
	}
	schemaguard.Check(t, schema, schemaguard.Case{Name: "annotation_queues", Columns: queueListColumns, Model: QueueReadModel{}, Tables: map[string]string{"": "annotation_queues"}})
	schemaguard.Check(t, schema, schemaguard.Case{Name: "annotation_queue_items", Columns: itemListColumns, Model: QueueItemReadModel{}, Tables: map[string]string{"": "annotation_queue_items"}})
}
