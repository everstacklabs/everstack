package worker

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestPrivateCoordinatorRequiresVerifiedIdentity(t *testing.T) {
	t.Setenv("EVS_CHANNEL_REDIS_PASSWORD", "")
	if _, err := NewCoordinator("localhost:6379", t.TempDir()); err == nil {
		t.Fatal("missing password accepted")
	}
	t.Setenv("EVS_CHANNEL_REDIS_PASSWORD", "test-password")
	if _, err := NewCoordinator("localhost:6379", t.TempDir()); err == nil {
		t.Fatal("missing trust bundle accepted")
	}
	child, err := command(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range child.Env {
		if pair == "EVS_CHANNEL_REDIS_PASSWORD=test-password" {
			t.Fatal("child inherited credentials")
		}
	}
}

func TestPrivateCoordinatorLease(t *testing.T) {
	addr := os.Getenv("EVS_TEST_CHANNEL_COORDINATOR")
	if addr == "" {
		t.Skip("disposable TLS coordinator required")
	}
	client, err := NewCoordinator(addr, os.Getenv("EVS_TEST_CHANNEL_CERT_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := checkLease(ctx, client); err != nil {
		t.Fatal(err)
	}
}
