package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/storage"
)

func TestRetiredGenerationGraceAndCurrentProtection(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	old := publishTestSnapshot(t, s, "old")
	current := publishTestSnapshot(t, s, "current")
	ctx := context.Background()
	if err := s.PruneRetiredGenerations(ctx, "tenant", "sandbox", time.Now()); err != nil {
		t.Fatal(err)
	}
	if readTestStream(t, s, old) != "old" {
		t.Fatal("retired generation lost during restore grace")
	}
	// A retirement marker for the current head must never collect it.
	if err := s.retireGeneration(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err := s.PruneRetiredGenerations(ctx, "tenant", "sandbox", time.Now().Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if blob.has("snapshots", old.Streams[0].Key) {
		t.Fatal("retired generation leaked after grace")
	}
	if readTestStream(t, s, current) != "current" {
		t.Fatal("collected current generation")
	}
}

func TestRetirementRejectsForeignOwnershipWithoutDeletingObjects(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	m := publishTestSnapshot(t, s, "current")
	m.TenantID = "victim"
	raw, _ := json.Marshal(retiredGeneration{*m, time.Now().Add(-25 * time.Hour)})
	blob.put("snapshots", sandboxPrefix("tenant", "sandbox")+"/retired/"+m.Generation+".json", raw, "")
	if err := s.PruneRetiredGenerations(context.Background(), "tenant", "sandbox", time.Now()); err == nil {
		t.Fatal("accepted foreign retirement marker")
	}
	if len(blob.deleted) != 0 {
		t.Fatal("deleted objects before validating retirement owner")
	}
}

type unavailableManifestBlob struct{ *memBlob }

func (b unavailableManifestBlob) Get(ctx context.Context, bucket, key string) (*storage.ObjectReader, error) {
	if key == manifestKey("tenant", "sandbox") {
		return nil, errors.New("object store unavailable")
	}
	return b.memBlob.Get(ctx, bucket, key)
}

func TestDiscardUnpublishedRetainsAmbiguousPublication(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	m := publishTestSnapshot(t, s, "committed despite lost response")
	if err := s.DiscardUnpublished(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if !blob.has("snapshots", m.Streams[0].Key) {
		t.Fatal("discard deleted published generation")
	}
	unavailable := NewFromObjectStore(unavailableManifestBlob{blob}, "snapshots")
	if err := unavailable.DiscardUnpublished(context.Background(), m); err == nil {
		t.Fatal("expected unavailable head to prevent cleanup")
	}
	if !blob.has("snapshots", m.Streams[0].Key) {
		t.Fatal("discard deleted generation with unknown publication status")
	}
	publishTestSnapshot(t, s, "new head")
	if err := s.DiscardUnpublished(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if blob.has("snapshots", m.Streams[0].Key) {
		t.Fatal("discard left unreferenced private stream")
	}
}
