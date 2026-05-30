package volstore

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"testing"
)

func TestBucketName(t *testing.T) {
	// R2 bucket names: 3-63 chars, lowercase alphanumeric + hyphens.
	re := regexp.MustCompile(`^[a-z0-9-]{3,63}$`)
	for _, tenant := range []string{
		"inst_abc123",
		"550e8400-e29b-41d4-a716-446655440000",
		"Tenant With CAPS and spaces!!",
		"",
	} {
		got := BucketName(tenant)
		if !re.MatchString(got) {
			t.Fatalf("BucketName(%q) = %q is not a valid R2 bucket name", tenant, got)
		}
	}
	// Deterministic.
	if BucketName("inst_x") != BucketName("inst_x") {
		t.Fatal("BucketName not deterministic")
	}
	// Distinct tenants → distinct buckets.
	if BucketName("a") == BucketName("b") {
		t.Fatal("BucketName collision across tenants")
	}
}

func TestDeriveSecretAccessKey(t *testing.T) {
	val := "8M7wS6hCpXVc-DoRnPPY_UCWPgy8aea4Wy6kCe5T"
	sum := sha256.Sum256([]byte(val))
	want := hex.EncodeToString(sum[:])
	if got := deriveSecretAccessKey(val); got != want {
		t.Fatalf("deriveSecretAccessKey = %q, want %q", got, want)
	}
	if len(deriveSecretAccessKey(val)) != 64 {
		t.Fatal("secret access key must be 64 hex chars")
	}
}

func TestNewNilWhenUnconfigured(t *testing.T) {
	if New(nil, Config{}) != nil {
		t.Fatal("New(nil db) should return nil")
	}
}
