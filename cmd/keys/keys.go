// Package keys implements API key management commands for the Everstack CLI.
package keys

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	apikeyv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/api_key/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const oneTimeSecretNote = "Store this secret now. It will not be shown again."

type apiKeyView struct {
	ID         string `json:"id" yaml:"id"`
	Name       string `json:"name" yaml:"name"`
	Type       string `json:"type" yaml:"type"`
	Hint       string `json:"hint,omitempty" yaml:"hint,omitempty"`
	LastUsedAt string `json:"last_used_at,omitempty" yaml:"last_used_at,omitempty"`
	CreatedAt  string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type apiKeySecretResult struct {
	APIKey apiKeyView `json:"api_key" yaml:"api_key"`
	Secret string     `json:"secret" yaml:"secret"`
	Note   string     `json:"note" yaml:"note"`
}

type revokeResult struct {
	ID      string `json:"id" yaml:"id"`
	Revoked bool   `json:"revoked" yaml:"revoked"`
	Message string `json:"message,omitempty" yaml:"message,omitempty"`
}

// New creates the `evs keys` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Manage Everstack API keys",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(newCreateCmd())
	// rotate and update are implemented here but hidden: the server still
	// answers Unimplemented for RegenerateApiKey and UpdateApiKey. Unhide them
	// when internal/api/grpc/api_key/v1 implements those RPCs.
	rotate := newRotateCmd()
	rotate.Hidden = true
	update := newUpdateCmd()
	update.Hidden = true
	cmd.AddCommand(rotate)
	cmd.AddCommand(update)
	cmd.AddCommand(newRevokeCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List API keys",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			items, err := listAPIKeys(cmd.Context(), factory)
			if err != nil {
				return err
			}
			views := make([]apiKeyView, 0, len(items))
			for _, item := range items {
				views = append(views, newAPIKeyView(item))
			}
			if handled, err := cmdutil.PrintStructured(cmd, views); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(views))
			for _, item := range views {
				rows = append(rows, []string{item.ID, item.Name, item.Type, item.Hint, item.LastUsedAt, item.CreatedAt})
			}
			printer.Table([]string{"ID", "NAME", "TYPE", "HINT", "LAST USED", "CREATED"}, rows)
			return nil
		},
	}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get <id|name>",
		Short: "Get an API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			id, err := resolveAPIKeyID(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.APIKeys().GetApiKey(cmd.Context(), connect.NewRequest(&apikeyv1.GetApiKeyRequest{Id: id}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if resp.Msg.GetApiKey() == nil {
				return fmt.Errorf("API key %q was not found", args[0])
			}
			return printAPIKey(cmd, newAPIKeyView(resp.Msg.GetApiKey()))
		},
	}
}

func newCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "create <name>",
		Short: "Create an organization API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			resp, err := factory.APIKeys().CreateApiKey(cmd.Context(), connect.NewRequest(&apikeyv1.CreateApiKeyRequest{
				Name: args[0],
				Type: apikeyv1.ApiKeyType_API_KEY_TYPE_ORG,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printOneTimeSecret(cmd, resp.Msg.GetApiKey())
		},
	}
}

func newRotateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate <id|name>",
		Short: "Rotate an API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			id, err := resolveAPIKeyID(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.APIKeys().RegenerateApiKey(cmd.Context(), connect.NewRequest(&apikeyv1.RegenerateApiKeyRequest{Id: id}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printOneTimeSecret(cmd, resp.Msg.GetApiKey())
		},
	}
}

func newUpdateCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "update <id|name>",
		Short: "Rename an API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("name") || strings.TrimSpace(name) == "" {
				return fmt.Errorf("--name is required")
			}
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			id, err := resolveAPIKeyID(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.APIKeys().UpdateApiKey(cmd.Context(), connect.NewRequest(&apikeyv1.UpdateApiKeyRequest{
				Id:   id,
				Name: &name,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			if resp.Msg.GetApiKey() == nil {
				return fmt.Errorf("server returned an empty API key")
			}
			return printAPIKey(cmd, newAPIKeyView(resp.Msg.GetApiKey()))
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new API key name")
	return cmd
}

func newRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <id|name>",
		Short: "Revoke an API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			id, err := resolveAPIKeyID(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Revoke API key %q?", args[0])) {
				return fmt.Errorf("API key revocation cancelled")
			}
			resp, err := factory.APIKeys().DeleteApiKey(cmd.Context(), connect.NewRequest(&apikeyv1.DeleteApiKeyRequest{Id: id}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := revokeResult{ID: id, Revoked: resp.Msg.GetSuccess(), Message: resp.Msg.GetMessage()}
			if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Line(fmt.Sprintf("Revoked API key %q.", args[0]))
			return nil
		},
	}
}

func requireFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func listAPIKeys(ctx context.Context, factory *client.Factory) ([]*apikeyv1.ApiKey, error) {
	resp, err := factory.APIKeys().ListApiKeys(ctx, connect.NewRequest(&apikeyv1.ListApiKeysRequest{}))
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	return resp.Msg.GetApiKeys(), nil
}

func resolveAPIKeyID(ctx context.Context, factory *client.Factory, identifier string) (string, error) {
	items, err := listAPIKeys(ctx, factory)
	if err != nil {
		return "", err
	}
	for _, item := range items {
		if item.GetId() == identifier {
			return item.GetId(), nil
		}
	}
	var match string
	for _, item := range items {
		if item.GetName() != identifier {
			continue
		}
		if match != "" {
			return "", fmt.Errorf("more than one API key is named %q; use an ID", identifier)
		}
		match = item.GetId()
	}
	if match == "" {
		return "", fmt.Errorf("API key %q was not found", identifier)
	}
	return match, nil
}

func printAPIKey(cmd *cobra.Command, item apiKeyView) error {
	if handled, err := cmdutil.PrintStructured(cmd, item); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{
		{"ID", item.ID},
		{"Name", item.Name},
		{"Type", item.Type},
		{"Hint", item.Hint},
		{"Last used", item.LastUsedAt},
		{"Created", item.CreatedAt},
		{"Updated", item.UpdatedAt},
	})
	return nil
}

func printOneTimeSecret(cmd *cobra.Command, item *apikeyv1.ApiKey) error {
	if item == nil {
		return fmt.Errorf("server returned an empty API key")
	}
	secret := item.GetHash()
	if secret == "" {
		return fmt.Errorf("server did not return the one-time API key secret")
	}
	result := apiKeySecretResult{
		APIKey: newAPIKeyView(item),
		Secret: secret,
		Note:   oneTimeSecretNote,
	}
	if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{
		{"ID", result.APIKey.ID},
		{"Name", result.APIKey.Name},
		{"Type", result.APIKey.Type},
		{"Secret", result.Secret},
		{"Note", result.Note},
	})
	return nil
}

func newAPIKeyView(item *apikeyv1.ApiKey) apiKeyView {
	if item == nil {
		return apiKeyView{}
	}
	return apiKeyView{
		ID:         item.GetId(),
		Name:       item.GetName(),
		Type:       apiKeyTypeName(item.GetType()),
		Hint:       item.GetSensitiveId(),
		LastUsedAt: timestampString(item.GetLastUsedAt()),
		CreatedAt:  timestampString(item.GetCreatedAt()),
		UpdatedAt:  timestampString(item.GetUpdatedAt()),
	}
}

func apiKeyTypeName(keyType apikeyv1.ApiKeyType) string {
	switch keyType {
	case apikeyv1.ApiKeyType_API_KEY_TYPE_USER:
		return "user"
	case apikeyv1.ApiKeyType_API_KEY_TYPE_ORG:
		return "org"
	default:
		return "unspecified"
	}
}

func timestampString(timestamp *timestamppb.Timestamp) string {
	if timestamp == nil {
		return ""
	}
	return timestamp.AsTime().UTC().Format("2006-01-02T15:04:05Z")
}
