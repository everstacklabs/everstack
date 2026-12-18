package scopes

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Cards carry only short plain names out of free-form labels and images.
func TestCardNames(t *testing.T) {
	for in, want := range map[string]string{
		"next": "next", "Next.js": "next.js", "vite": "vite", "": "",
		"<img>": "", "next js": "", "a/b": "", "abcdefghijklmnopqrstuvwxyz": "",
	} {
		require.Equal(t, want, frameworkName(in), in)
	}
	for in, want := range map[string]string{
		"ubuntu:24.04": "ubuntu", "registry.example/team/node:22": "node", "node@sha256:abc": "node",
	} {
		require.Equal(t, want, imageName(in), in)
	}
}
