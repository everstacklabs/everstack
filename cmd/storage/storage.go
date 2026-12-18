// Package storage implements object storage configuration commands for the Everstack CLI.
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	storagev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/storage/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

type configView struct {
	ID            string `json:"id" yaml:"id"`
	Provider      string `json:"provider" yaml:"provider"`
	Endpoint      string `json:"endpoint,omitempty" yaml:"endpoint,omitempty"`
	Region        string `json:"region,omitempty" yaml:"region,omitempty"`
	Bucket        string `json:"bucket,omitempty" yaml:"bucket,omitempty"`
	PathPrefix    string `json:"path_prefix,omitempty" yaml:"path_prefix,omitempty"`
	Default       bool   `json:"default" yaml:"default"`
	Enabled       bool   `json:"enabled" yaml:"enabled"`
	SystemManaged bool   `json:"system_managed" yaml:"system_managed"`
}

type credentials struct {
	AccessKeyID     string `json:"access_key_id" yaml:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key" yaml:"secret_access_key"`
}

// New creates the `evs storage` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "storage",
		Short:   "Manage object storage for Everstack",
		Long:    "An object storage configuration tells Everstack where to keep datasets, artifacts, uploads, and evaluation results.",
		Example: "  evs storage list\n  evs storage configure s3 --bucket company-ai --region eu-west-1\n  evs storage delete storage-123",
	}
	cmd.AddCommand(newListCmd(), newConfigureCmd(), newDeleteCmd(), newFilesCmd(), newUsageCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{Use: "list", Short: "List object storage configurations", Long: "A storage listing shows the object storage backends configured for this Everstack organization without exposing credentials.", Example: "  evs storage list\n  evs storage list -o json", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		factory, session, err := newFactory(cmd)
		if err != nil {
			return err
		}
		resp, err := factory.Storage().ListStorageConfigs(cmd.Context(), connect.NewRequest(&storagev1.ListStorageConfigsRequest{TenantId: session.TenantID}))
		if err != nil {
			return cmdutil.MapError(err)
		}
		items := make([]configView, 0, len(resp.Msg.GetConfigs()))
		for _, item := range resp.Msg.GetConfigs() {
			items = append(items, view(item))
		}
		if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"storage": items}); handled || err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No object storage configured. Add one with `evs storage configure <provider>`.")
			return nil
		}
		printer, err := cmdutil.Printer(cmd)
		if err != nil {
			return err
		}
		rows := make([][]string, 0, len(items))
		for _, item := range items {
			rows = append(rows, []string{item.ID, item.Provider, item.Bucket, item.Region, fmt.Sprint(item.Default), fmt.Sprint(item.Enabled)})
		}
		printer.Table([]string{"ID", "PROVIDER", "BUCKET", "REGION", "DEFAULT", "ENABLED"}, rows)
		return nil
	}}
}

func newConfigureCmd() *cobra.Command {
	var endpoint, region, bucket, pathPrefix, credentialsPath string
	var isDefault bool
	cmd := &cobra.Command{Use: "configure <provider>", Short: "Configure an object storage backend", Long: "A storage configuration connects Everstack to S3, R2, MinIO, GCS, or system-managed Everstack storage using write-only credentials.", Example: "  printf '%s\\n' '{\"access_key_id\":\"...\",\"secret_access_key\":\"...\"}' | evs storage configure s3 --bucket company-ai --region eu-west-1\n  evs storage configure r2 --bucket agent-data --endpoint https://example.r2.cloudflarestorage.com --credentials-file storage.yaml\n  evs storage configure everstack --default", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		provider, err := parseProvider(args[0])
		if err != nil {
			return err
		}
		secret := credentials{}
		if provider != storagev1.StorageProvider_STORAGE_PROVIDER_EVERSTACK {
			secret, err = readCredentials(cmd, credentialsPath)
			if err != nil {
				return err
			}
			if secret.AccessKeyID == "" || secret.SecretAccessKey == "" {
				return errors.New("access_key_id and secret_access_key are required through stdin, a secure prompt, or --credentials-file")
			}
		}
		factory, session, err := newFactory(cmd)
		if err != nil {
			return err
		}
		resp, err := factory.Storage().ConfigureStorage(cmd.Context(), connect.NewRequest(&storagev1.ConfigureStorageRequest{TenantId: session.TenantID, Provider: provider, Endpoint: endpoint, Region: region, Bucket: bucket, AccessKeyId: secret.AccessKeyID, SecretAccessKey: secret.SecretAccessKey, PathPrefix: pathPrefix, IsDefault: isDefault}))
		if err != nil {
			return redactError(err, secret)
		}
		out := view(resp.Msg.GetConfig())
		if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Configured %s object storage %q.\n", out.Provider, out.ID)
		cmdutil.Next(cmd, "storage", "list")
		return nil
	}}
	cmd.Flags().StringVar(&endpoint, "endpoint", "", "custom storage endpoint")
	cmd.Flags().StringVar(&region, "region", "", "storage region")
	cmd.Flags().StringVar(&bucket, "bucket", "", "storage bucket")
	cmd.Flags().StringVar(&pathPrefix, "path-prefix", "", "prefix added to stored object keys")
	cmd.Flags().BoolVar(&isDefault, "default", false, "make this the default storage configuration")
	cmd.Flags().StringVar(&credentialsPath, "credentials-file", "", "read access key ID and secret access key from a JSON or YAML file")
	return cmd
}

func newDeleteCmd() *cobra.Command {
	return &cobra.Command{Use: "delete <id>", Short: "Delete an object storage configuration", Long: "Deleting a storage configuration removes Everstack's connection metadata but does not claim to delete objects from the provider.", Example: "  evs storage delete storage-123\n  evs --yes storage delete storage-123", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete storage configuration %q? Existing provider objects will not be deleted.", args[0])) {
			return errors.New("storage configuration deletion cancelled")
		}
		factory, session, err := newFactory(cmd)
		if err != nil {
			return err
		}
		_, err = factory.Storage().DeleteStorageConfig(cmd.Context(), connect.NewRequest(&storagev1.DeleteStorageConfigRequest{TenantId: session.TenantID, ConfigId: args[0]}))
		if err != nil {
			return cmdutil.MapError(err)
		}
		out := map[string]any{"deleted": args[0], "provider_objects_deleted": false}
		if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Deleted storage configuration %q. Existing provider objects were not deleted.\n", args[0])
		return nil
	}}
}

func view(item *storagev1.StorageConfig) configView {
	if item == nil {
		return configView{}
	}
	return configView{ID: item.GetId(), Provider: strings.ToLower(strings.TrimPrefix(item.GetProvider().String(), "STORAGE_PROVIDER_")), Endpoint: item.GetEndpoint(), Region: item.GetRegion(), Bucket: item.GetBucket(), PathPrefix: item.GetPathPrefix(), Default: item.GetIsDefault(), Enabled: item.GetEnabled(), SystemManaged: item.GetSystemManaged()}
}

func parseProvider(value string) (storagev1.StorageProvider, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "s3":
		return storagev1.StorageProvider_STORAGE_PROVIDER_S3, nil
	case "r2":
		return storagev1.StorageProvider_STORAGE_PROVIDER_R2, nil
	case "minio":
		return storagev1.StorageProvider_STORAGE_PROVIDER_MINIO, nil
	case "gcs":
		return storagev1.StorageProvider_STORAGE_PROVIDER_GCS, nil
	case "everstack":
		return storagev1.StorageProvider_STORAGE_PROVIDER_EVERSTACK, nil
	default:
		return 0, fmt.Errorf("unsupported storage provider %q; use s3, r2, minio, gcs, or everstack", value)
	}
}

func readCredentials(cmd *cobra.Command, path string) (credentials, error) {
	var data []byte
	var err error
	if path != "" {
		data, err = os.ReadFile(path)
	} else if file, ok := cmd.InOrStdin().(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(cmd.ErrOrStderr(), "Storage credentials as JSON: ")
		data, err = term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(cmd.ErrOrStderr())
	} else {
		data, err = io.ReadAll(io.LimitReader(cmd.InOrStdin(), 64*1024+1))
	}
	if err != nil {
		return credentials{}, fmt.Errorf("read storage credentials: %w", err)
	}
	if len(data) > 64*1024 {
		return credentials{}, errors.New("storage credentials are too large")
	}
	var value credentials
	if json.Unmarshal(data, &value) != nil {
		if err := yaml.Unmarshal(data, &value); err != nil {
			return credentials{}, errors.New("storage credentials must be JSON or YAML")
		}
	}
	return value, nil
}

func redactError(err error, secret credentials) error {
	message := cmdutil.MapError(err).Error()
	for _, value := range []string{secret.AccessKeyID, secret.SecretAccessKey} {
		if value != "" {
			message = strings.ReplaceAll(message, value, "[REDACTED]")
		}
	}
	return errors.New(message)
}
func newFactory(cmd *cobra.Command) (*client.Factory, cliruntime.Session, error) {
	return cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
}
