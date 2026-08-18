package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/catalogdistribution"
)

const signingKeyEnvironmentVariable = "EVS_CATALOG_SIGNING_PRIVATE_KEY"

func main() {
	if err := run(context.Background(), os.Args[1:], os.Getenv, time.Now, os.Stdout, publishReleaseToR2); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type publishReleaseFunc func(context.Context, func(string) string, releaseArtifacts) error

func run(
	ctx context.Context,
	args []string,
	getenv func(string) string,
	now func() time.Time,
	output io.Writer,
	publishRelease publishReleaseFunc,
) error {
	if len(args) > 0 && args[0] == "keygen" {
		return generateSigningKey(args[1:], output)
	}

	flags := flag.NewFlagSet("catalog-release", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	catalogDir := flags.String("catalog-dir", "model-catalog", "catalog source directory")
	outDir := flags.String("out", "model-catalog/dist/v1", "release output directory")
	channelName := flags.String("channel", "stable", "channel to promote")
	publish := flags.Bool("publish", false, "publish the immutable bundle and then promote the channel in R2")
	if err := flags.Parse(args); err != nil {
		return err
	}

	privateKey, err := loadPrivateKey(getenv(signingKeyEnvironmentVariable))
	if err != nil {
		return err
	}
	versionData, err := os.ReadFile(filepath.Join(*catalogDir, "version.txt"))
	if err != nil {
		return fmt.Errorf("read catalog version: %w", err)
	}
	version := strings.TrimSpace(string(versionData))
	manifest, err := validator.LoadCatalogManifest(*catalogDir)
	if err != nil {
		return fmt.Errorf("read catalog manifest: %w", err)
	}
	if manifest.Version != version {
		return fmt.Errorf("catalog manifest version is %q, version.txt is %q", manifest.Version, version)
	}
	models, providers, err := validator.LoadCatalogFromDirectory(*catalogDir)
	if err != nil {
		return fmt.Errorf("build aggregated catalog: %w", err)
	}
	changelog, err := os.ReadFile(filepath.Join(*catalogDir, "changelog.yaml"))
	if err != nil {
		return fmt.Errorf("read catalog changelog: %w", err)
	}

	bundle, digest, err := catalogdistribution.BuildBundle(version, models, providers, changelog)
	if err != nil {
		return err
	}
	bundlePath := filepath.ToSlash(filepath.Join("releases", version, "catalog.bundle.json"))
	channel, err := catalogdistribution.SignChannel(privateKey, catalogdistribution.Channel{
		Channel:      *channelName,
		Version:      version,
		BundlePath:   bundlePath,
		BundleSHA256: digest,
		BundleSize:   int64(len(bundle)),
		PublishedAt:  now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return err
	}

	bundleOutput := filepath.Join(*outDir, filepath.FromSlash(bundlePath))
	channelOutput := filepath.Join(*outDir, "channels", *channelName+".json")
	if err := writeFileAtomically(bundleOutput, bundle); err != nil {
		return fmt.Errorf("write catalog bundle: %w", err)
	}
	if err := writeFileAtomically(channelOutput, channel); err != nil {
		return fmt.Errorf("write catalog channel: %w", err)
	}
	if *publish {
		if publishRelease == nil {
			return fmt.Errorf("catalog release publisher is not configured")
		}
		if err := publishRelease(ctx, getenv, releaseArtifacts{
			Version:     version,
			ChannelName: *channelName,
			BundlePath:  bundlePath,
			Bundle:      bundle,
			Channel:     channel,
		}); err != nil {
			return fmt.Errorf("publish catalog release: %w", err)
		}
	}

	_, _ = fmt.Fprintf(output, "catalog release %s built\nbundle: %s\nchannel: %s\n", version, bundleOutput, channelOutput)
	if *publish {
		_, _ = fmt.Fprintln(output, "published: R2")
	}
	return nil
}

func loadPrivateKey(encoded string) (ed25519.PrivateKey, error) {
	if strings.TrimSpace(encoded) == "" {
		return nil, fmt.Errorf("%s is required", signingKeyEnvironmentVariable)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", signingKeyEnvironmentVariable, err)
	}
	if len(decoded) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%s must decode to %d bytes", signingKeyEnvironmentVariable, ed25519.PrivateKeySize)
	}
	return ed25519.PrivateKey(decoded), nil
}

func writeFileAtomically(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	temporaryPath := path + ".tmp"
	if err := os.WriteFile(temporaryPath, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
