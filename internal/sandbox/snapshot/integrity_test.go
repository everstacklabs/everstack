package snapshot

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func publishTestSnapshot(t *testing.T, s *ObjectStoreBacked, content string) *Manifest {
	t.Helper()
	rec, err := s.PutStream(context.Background(), "tenant", "sandbox", KindRootfs, "", strings.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	m := Manifest{TenantID: "tenant", SandboxID: "sandbox", Backend: "firecracker", Streams: []StreamRecord{rec}}
	if err := s.PutManifest(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetManifest(context.Background(), "tenant", "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func readTestStream(t *testing.T, s Store, m *Manifest) string {
	t.Helper()
	r, err := OpenStream(context.Background(), s, m, KindRootfs)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSnapshotReplacementPreservesPublishedAndPinnedGeneration(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	old := publishTestSnapshot(t, s, "original")
	// Crash after an upload, before publishing its manifest.
	if _, err := s.PutStream(context.Background(), "tenant", "sandbox", KindRootfs, "", strings.NewReader("uncommitted")); err != nil {
		t.Fatal(err)
	}
	current, err := s.GetManifest(context.Background(), "tenant", "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	if got := readTestStream(t, s, current); got != "original" {
		t.Fatalf("failed replacement destroyed previous data: %q", got)
	}
	latest := publishTestSnapshot(t, s, "replacement")
	if old.Generation == latest.Generation {
		t.Fatal("reused generation")
	}
	if got := readTestStream(t, s, old); got != "original" {
		t.Fatalf("pinned read changed: %q", got)
	}
	if got := readTestStream(t, s, latest); got != "replacement" {
		t.Fatal(got)
	}
	if err := s.PutManifest(context.Background(), *old); err == nil {
		t.Fatal("immutable generation overwritten")
	}
}

func TestSnapshotRejectsCorruptAndTruncatedObjects(t *testing.T) {
	for _, data := range []string{"corrupt!", "short", "original plus extra"} {
		t.Run(data, func(t *testing.T) {
			blob := newMemBlob()
			s := NewFromObjectStore(blob, "snapshots")
			m := publishTestSnapshot(t, s, "original")
			blob.put("snapshots", m.Streams[0].Key, []byte(data), "")
			r, err := OpenStream(context.Background(), s, m, KindRootfs)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if _, err := io.ReadAll(r); err == nil {
				t.Fatal("accepted damaged stream")
			}
		})
	}
}

func TestSnapshotRejectsForeignManifestAndObject(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	m := publishTestSnapshot(t, s, "original")
	m.TenantID = "victim"
	body, _ := json.Marshal(m)
	blob.put("snapshots", manifestKey("tenant", "sandbox"), body, "")
	if _, err := s.GetManifest(context.Background(), "tenant", "sandbox"); err == nil {
		t.Fatal("accepted foreign manifest")
	}
	m.TenantID = "tenant"
	m.Streams[0].Key = strings.Replace(m.Streams[0].Key, "tenants/tenant/", "tenants/victim/", 1)
	blob.put("snapshots", m.Streams[0].Key, []byte("original"), "")
	if _, err := OpenStream(context.Background(), s, m, KindRootfs); err == nil {
		t.Fatal("accepted foreign object")
	}
	for _, id := range []string{"..", "tenant/../../victim", "tenant\\victim"} {
		if _, err := s.GetManifest(context.Background(), id, "sandbox"); err == nil {
			t.Fatalf("accepted unsafe tenant %q", id)
		}
	}
}

func TestLegacySnapshotRemainsReadableWithSizeVerification(t *testing.T) {
	blob := newMemBlob()
	s := NewFromObjectStore(blob, "snapshots")
	m := Manifest{TenantID: "tenant", SandboxID: "sandbox", Streams: []StreamRecord{{Kind: KindRootfs, SizeBytes: 8}}}
	body, _ := json.Marshal(m)
	blob.put("snapshots", manifestKey("tenant", "sandbox"), body, "")
	blob.put("snapshots", key("tenant", "sandbox", KindRootfs), []byte("original"), "")
	got, err := s.GetManifest(context.Background(), "tenant", "sandbox")
	if err != nil {
		t.Fatal(err)
	}
	if readTestStream(t, s, got) != "original" {
		t.Fatal("legacy restore changed")
	}
}
