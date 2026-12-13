//go:build recoveryqualification

package sandbox_test

import (
	"github.com/everstacklabs/everstack/internal/sandbox"
	"github.com/everstacklabs/everstack/internal/sandbox/docker"
	"os"
	"testing"
)

func TestQualificationWorkspaceTransfer(t *testing.T) {
	if os.Getenv("EVS_QUALIFY_WORKSPACE_OUTPUT") == "" {
		t.Skip("workspace qualification disabled")
	}
	b, err := docker.New(docker.DockerConfig{Host: os.Getenv("DOCKER_HOST")})
	if err != nil {
		t.Fatal(err)
	}
	sandbox.QualifyWorkspaceTransfer(t, b)
}
