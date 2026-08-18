package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/everstacklabs/everstack/internal/catalogdistribution"
)

func TestRunBuildsVerifiableRelease(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	fixedTime := time.Date(2026, 8, 17, 16, 30, 0, 0, time.UTC)
	getenv := func(key string) string {
		if key == signingKeyEnvironmentVariable {
			return base64.StdEncoding.EncodeToString(privateKey)
		}
		return ""
	}

	if err := run(
		context.Background(),
		[]string{"--catalog-dir", "../../model-catalog", "--out", outDir},
		getenv,
		func() time.Time { return fixedTime },
		os.Stdout,
		nil,
	); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	versionData, err := os.ReadFile("../../model-catalog/version.txt")
	if err != nil {
		t.Fatal(err)
	}
	wantVersion := string(bytes.TrimSpace(versionData))

	channelData, err := os.ReadFile(filepath.Join(outDir, "channels", "stable.json"))
	if err != nil {
		t.Fatal(err)
	}
	channel, err := catalogdistribution.VerifyChannel(
		map[string]ed25519.PublicKey{catalogdistribution.PublicKeyID(publicKey): publicKey},
		channelData,
		"stable",
	)
	if err != nil {
		t.Fatalf("VerifyChannel() error = %v", err)
	}
	if channel.Version != wantVersion || channel.PublishedAt != fixedTime.Format(time.RFC3339) {
		t.Fatalf("channel = %#v", channel)
	}
	if _, err := os.Stat(filepath.Join(outDir, filepath.FromSlash(channel.BundlePath))); err != nil {
		t.Fatal(err)
	}
}

func TestRunPublishesAfterWritingRelease(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	getenv := func(key string) string {
		if key == signingKeyEnvironmentVariable {
			return base64.StdEncoding.EncodeToString(privateKey)
		}
		return ""
	}
	called := false
	publish := func(_ context.Context, _ func(string) string, artifacts releaseArtifacts) error {
		called = true
		if len(artifacts.Bundle) == 0 || len(artifacts.Channel) == 0 {
			t.Fatal("publisher received incomplete artifacts")
		}
		if _, err := os.Stat(filepath.Join(outDir, filepath.FromSlash(artifacts.BundlePath))); err != nil {
			t.Fatalf("publisher called before local bundle was written: %v", err)
		}
		if _, err := os.Stat(filepath.Join(outDir, "channels", artifacts.ChannelName+".json")); err != nil {
			t.Fatalf("publisher called before local channel was written: %v", err)
		}
		return nil
	}

	if err := run(
		context.Background(),
		[]string{"--catalog-dir", "../../model-catalog", "--out", outDir, "--publish"},
		getenv,
		time.Now,
		os.Stdout,
		publish,
	); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if !called {
		t.Fatal("publisher was not called")
	}
}
