package snapshot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func checkpointOwner() CheckpointOwner {
	return CheckpointOwner{TenantID: "tenant", SandboxID: "parent", Incarnation: "incarnation", RunID: "run"}
}
func claimChunk(context.Context, CheckpointChunk) (bool, error) { return true, nil }

func TestFilesystemCheckpointIncrementalAndIndependentOfParentGC(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	first := bytes.Repeat([]byte("a"), checkpointChunkBytes)
	second := bytes.Repeat([]byte("b"), checkpointChunkBytes)
	m1, err := s.PutFilesystemCheckpoint(context.Background(), "one", checkpointOwner(), io.MultiReader(bytes.NewReader(first), bytes.NewReader(first)), 2*checkpointChunkBytes, checkpointChunkBytes, claimChunk)
	if err != nil {
		t.Fatal(err)
	}
	if m1.StoredBytes != m1.Chunks[0].StoredBytes {
		t.Fatal("repeated blocks charged twice")
	}
	m2, err := s.PutFilesystemCheckpoint(context.Background(), "two", checkpointOwner(), io.MultiReader(bytes.NewReader(first), bytes.NewReader(second)), 2*checkpointChunkBytes, checkpointChunkBytes, claimChunk)
	if err != nil {
		t.Fatal(err)
	}
	if m1.Chunks[0].SHA256 != m2.Chunks[0].SHA256 {
		t.Fatal("unchanged chunk was not reused")
	}
	objects := 0
	for _, key := range blob.keys("snapshots") {
		if strings.Contains(key, "/checkpoint-objects/") {
			objects++
		}
	}
	if objects != 2 {
		t.Fatalf("incremental capture wrote %d objects, want 2", objects)
	}
	if err := s.Delete(context.Background(), "tenant", "parent"); err != nil {
		t.Fatal(err)
	}
	var restored bytes.Buffer
	if err := s.RestoreFilesystemCheckpoint(context.Background(), "tenant", "one", &restored); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(restored.Bytes(), append(append([]byte{}, first...), first...)) {
		t.Fatal("parent deletion changed retained checkpoint")
	}
}

func TestFilesystemCheckpointCorruptionOwnershipAndReservation(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	m, err := s.PutFilesystemCheckpoint(context.Background(), "one", checkpointOwner(), strings.NewReader("files and installed tools"), 100, 1000, claimChunk)
	if err != nil {
		t.Fatal(err)
	}
	key := checkpointChunkKey("tenant", m.Chunks[0].SHA256)
	blob.corruptOnGet[key] = true
	var out bytes.Buffer
	if err := s.RestoreFilesystemCheckpoint(context.Background(), "tenant", "one", &out); err == nil || out.Len() != 0 {
		t.Fatal("released corrupt chunk")
	}
	blob.corruptOnGet[key] = false
	m.Owner.TenantID = "foreign"
	payload, _ := json.Marshal(m)
	blob.put("snapshots", checkpointManifestKey("tenant", "one"), payload, "")
	if _, err := s.GetFilesystemCheckpoint(context.Background(), "tenant", "one"); err == nil {
		t.Fatal("accepted foreign checkpoint")
	}
	if _, err := s.PutFilesystemCheckpoint(context.Background(), "two", checkpointOwner(), strings.NewReader("too much"), 1, 1000, claimChunk); err == nil {
		t.Fatal("exceeded scan reservation")
	}
	denied := errors.New("lease lost")
	if _, err := s.PutFilesystemCheckpoint(context.Background(), "three", checkpointOwner(), strings.NewReader("files"), 100, 1000, func(context.Context, CheckpointChunk) (bool, error) { return false, denied }); !errors.Is(err, denied) {
		t.Fatalf("ignored fencing refusal: %v", err)
	}
	if blob.has("snapshots", checkpointManifestKey("tenant", "three")) {
		t.Fatal("failed capture published a manifest")
	}
}
