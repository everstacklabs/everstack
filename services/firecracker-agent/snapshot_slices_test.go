package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestStreamSlicesReassemblesLargeArchive(t *testing.T) {
	archive := make([]byte, 38_923_605) // the bold-elk workspace that could not stop
	_, _ = rand.Read(archive)
	var reads int
	read := func(offset, n int64) ([]byte, error) {
		reads++
		return archive[offset : offset+n], nil
	}
	var got bytes.Buffer
	if err := streamSlices(int64(len(archive)), snapshotSliceBytes, read, func(b []byte) error { got.Write(b); return nil }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), archive) {
		t.Fatal("reassembled archive differs")
	}
	if want := (len(archive) + snapshotSliceBytes - 1) / snapshotSliceBytes; reads != want {
		t.Fatalf("reads = %d, want %d", reads, want)
	}
	// Every slice's base64 must fit the guest's 1 MiB exec output cap.
	if base64.StdEncoding.EncodedLen(snapshotSliceBytes) >= 1<<20 {
		t.Fatal("slice too large for the exec output cap")
	}
}

func TestStreamSlicesRejectsShortSlice(t *testing.T) {
	read := func(offset, n int64) ([]byte, error) { return make([]byte, n-1), nil }
	err := streamSlices(10, 4, read, func([]byte) error { return nil })
	if err == nil {
		t.Fatal("a short slice must fail the snapshot, not save a truncated archive")
	}
	boom := errors.New("vsock gone")
	if err := streamSlices(10, 4, func(int64, int64) ([]byte, error) { return nil, boom }, func([]byte) error { return nil }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

// The slice command must reproduce the file byte for byte with real dd.
func TestSliceCommandRoundTrips(t *testing.T) {
	if _, err := exec.LookPath("dd"); err != nil {
		t.Skip("dd not available")
	}
	if out, _ := exec.Command("sh", "-c", "dd --version 2>&1 | head -1").Output(); !bytes.Contains(out, []byte("coreutils")) {
		t.Skip("needs GNU dd (skip_bytes); the guest runs coreutils")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "a.tgz")
	data := make([]byte, 3*snapshotSliceBytes+123)
	_, _ = rand.Read(data)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	read := func(offset, n int64) ([]byte, error) {
		out, err := exec.Command("sh", "-c", sliceCommand(path, offset, n)).Output()
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.DecodeString(string(bytes.TrimSpace(out)))
	}
	if err := streamSlices(int64(len(data)), snapshotSliceBytes, read, func(b []byte) error { got.Write(b); return nil }); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), data) {
		t.Fatal("dd slices did not reproduce the file")
	}
}

func TestLastLine(t *testing.T) {
	if got := lastLine("Welcome\n38923605\n"); got != "38923605" {
		t.Fatalf("lastLine = %q", got)
	}
}
