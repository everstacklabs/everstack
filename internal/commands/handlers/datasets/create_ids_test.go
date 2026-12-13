package datasets

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/everstacklabs/everstack/internal/database"
)

func payloadID(t *testing.T, ev database.Event) string {
	t.Helper()
	var p map[string]interface{}
	if err := json.Unmarshal(ev.Payload, &p); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	id, _ := p["id"].(string)
	return id
}

// The RPC layer returns cmd.ID to the caller, so the projected row must be
// stored under that same id.
func TestCreateCommandsPersistTheReturnedID(t *testing.T) {
	ctx := context.Background()
	h := NewDatasetsCommandHandler()

	ds := NewCreateDatasetCommand("tenant-a", "golden", "", "user-a", "", nil)
	evs, err := h.Handle(ctx, ds)
	if err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if got := payloadID(t, evs[0]); got != ds.ID {
		t.Fatalf("dataset payload id = %q, want cmd.ID %q", got, ds.ID)
	}

	item := NewCreateDatasetItemCommand("tenant-a", ds.ID, "user-a", "", map[string]interface{}{"q": 1}, nil, nil, "", "")
	evs, err = h.Handle(ctx, item)
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	if got := payloadID(t, evs[0]); got != item.ID {
		t.Fatalf("item payload id = %q, want cmd.ID %q", got, item.ID)
	}

	a := NewCreateDatasetItemCommand("tenant-a", ds.ID, "user-a", "", map[string]interface{}{"q": 1}, nil, nil, "", "")
	b := NewCreateDatasetItemCommand("tenant-a", ds.ID, "user-a", "", map[string]interface{}{"q": 2}, nil, nil, "", "")
	batch := NewCreateDatasetItemBatchCommand("tenant-a", ds.ID, "user-a", "", []CreateDatasetItemCommand{*a, *b})
	evs, err = h.Handle(ctx, batch)
	if err != nil {
		t.Fatalf("create batch: %v", err)
	}
	var payload struct{ Items []struct{ ID string } }
	if len(evs) != 1 || evs[0].Type != "dataset_items.created" || json.Unmarshal(evs[0].Payload, &payload) != nil || len(payload.Items) != 2 || payload.Items[0].ID != a.ID || payload.Items[1].ID != b.ID {
		t.Fatalf("batch payload ids do not match the item command ids")
	}

	sc := NewCreateScoreConfigCommand("tenant-a", "accuracy", "NUMERIC", "", "user-a", "",
		nil, nil, nil, "", "", "", "", false, "", "", "", nil, nil, nil, false, nil, nil)
	evs, err = h.Handle(ctx, sc)
	if err != nil {
		t.Fatalf("create score config: %v", err)
	}
	if got := payloadID(t, evs[0]); got != sc.ID {
		t.Fatalf("score config payload id = %q, want cmd.ID %q", got, sc.ID)
	}
}
