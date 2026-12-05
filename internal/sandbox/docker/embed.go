package docker

import (
	"archive/tar"
	"bytes"
	"embed"
	"fmt"
	"io/fs"
)

//go:embed Dockerfile.base
var EmbeddedDockerfile []byte

// embeddedContext holds the files Dockerfile.base COPYs, at the same paths
// relative to this directory, so the embedded local build sees the same
// context as a `docker build internal/sandbox/docker`.
//
//go:embed common/shell
var embeddedContext embed.FS

// buildContextTar returns the tar build context for the embedded image:
// Dockerfile.base as "Dockerfile" plus every file in embeddedContext.
func buildContextTar() (*bytes.Buffer, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := add("Dockerfile", EmbeddedDockerfile); err != nil {
		return nil, fmt.Errorf("write Dockerfile to build context: %w", err)
	}
	err := fs.WalkDir(embeddedContext, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := embeddedContext.ReadFile(path)
		if err != nil {
			return err
		}
		return add(path, data)
	})
	if err != nil {
		return nil, fmt.Errorf("write %s to build context: %w", "common/", err)
	}
	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("close build context: %w", err)
	}
	return &buf, nil
}
