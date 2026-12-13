package docker

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/everstacklabs/everstack/internal/sandbox"
)

func TestArchiveCaptureDetectsTruncatedOrDamagedStreams(t *testing.T) {
	var data bytes.Buffer
	w := gzip.NewWriter(&data)
	if _, err := w.Write(make([]byte, 2048)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	compressed := data.Bytes()
	mutated := bytes.Clone(compressed)
	mutated[len(mutated)-6] ^= 1
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name  string
		ctx   context.Context
		src   []byte
		valid bool
	}{
		{"complete", t.Context(), compressed, true},
		{"truncated trailer", t.Context(), compressed[:len(compressed)-2], false},
		{"crc mismatch", t.Context(), mutated, false},
		{"canceled", ctx, compressed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "archive")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if _, err = f.Write(tc.src); err != nil {
				t.Fatal(err)
			}
			if err = checkArchive(tc.ctx, f); (err == nil) != tc.valid {
				t.Fatalf("archive check returned %v", err)
			}
		})
	}
}

func TestArchiveWriterPreventsOversizeWrites(t *testing.T) {
	var data bytes.Buffer
	w := &workspaceWriter{w: &data, remaining: 4}
	if _, err := w.Write([]byte("abcd")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("e")); !errors.Is(err, sandbox.ErrWorkspaceTooLarge) || data.String() != "abcd" {
		t.Fatalf("err=%v data=%q", err, data.String())
	}
}
