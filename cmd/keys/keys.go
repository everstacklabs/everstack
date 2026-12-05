// Package keys implements API key management commands for the Everstack CLI.
package keys

import (
	"context"
	"fmt"
	"strings"
	"time"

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
	PermissionMode string   `json:"permission_mode" yaml:"permission_mode"`
	Scopes         []string `json:"scopes,omitempty" yaml:"scopes,omitempty"`
	RequestsToday  int64    `json:"requests_today" yaml:"requests_today"`
	RequestsMonth  int64    `json:"requests_month" yaml:"requests_month"`
	ID             string   `json:"id" yaml:"id"`
	Name           string   `json:"name" yaml:"name"`
	Type           string   `json:"type" yaml:"type"`
	Hint           string   `json:"hint,omitempty" yaml:"hint,omitempty"`
	LastUsedAt     string   `json:"last_used_at,omitempty" yaml:"last_used_at,omitempty"`
	CreatedAt      string   `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt      string   `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
	ExpiresAt      string   `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	Expired        bool     `json:"expired" yaml:"expired"`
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
	// Rotation remains hidden until the server implements RegenerateApiKey.
	rotate := newRotateCmd()
	rotate.Hidden = true
	update := newUpdateCmd()
	update.Hidden = false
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
				rows = append(rows, []string{item.ID, item.Name, item.Type, item.Hint, item.LastUsedAt, item.CreatedAt, expiryLabel(item)})
			}
			printer.Table([]string{"ID", "NAME", "TYPE", "HINT", "LAST USED", "CREATED", "EXPIRES"}, rows)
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
	var expires string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create an organization API key",
		Example: `  evs keys create ci-deploy --expires 30d
  evs keys create contractor --expires 2027-01-31 --permissions read-only`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			permissions, err := keyPermissionsFlags(cmd, false)
			if err != nil {
				return err
			}
			expiresAt, err := parseExpiry(expires, time.Now())
			if err != nil {
				return err
			}
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			req := &apikeyv1.CreateApiKeyRequest{
				Name:        args[0],
				Permissions: permissions,
				Type:        apikeyv1.ApiKeyType_API_KEY_TYPE_ORG,
			}
			if expiresAt != nil {
				req.ExpiresAt = timestamppb.New(*expiresAt)
			}
			resp, err := factory.APIKeys().CreateApiKey(cmd.Context(), connect.NewRequest(req))
			if err != nil {
				return cmdutil.MapError(err)
			}
			created := resp.Msg.GetApiKey()
			if expiresAt != nil && created != nil && created.GetExpiresAt() == nil {
				// An older gateway drops the field and makes a permanent key.
				// Revoke it rather than hand out a credential that never expires.
				return revokeUnexpiringKey(cmd, factory, created.GetId())
			}
			return printOneTimeSecret(cmd, created)
		},
	}
	addPermissionFlags(cmd)
	cmd.Flags().StringVar(&expires, "expires", "never", expiresFlagHelp)
	return cmd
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
		Short: "Update an API key name or permissions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			permissions, err := keyPermissionsFlags(cmd, true)
			if err != nil {
				return err
			}
			var newName *string
			if cmd.Flags().Changed("name") {
				if strings.TrimSpace(name) == "" {
					return fmt.Errorf("--name cannot be empty")
				}
				newName = &name
			}
			if newName == nil && permissions == nil {
				return fmt.Errorf("provide --name or --permissions")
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
				Id:          id,
				Name:        newName,
				Permissions: permissions,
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
	addPermissionFlags(cmd)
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

func revokeUnexpiringKey(cmd *cobra.Command, factory *client.Factory, id string) error {
	const msg = "this server does not support API key expiry, so it created a key that never expires"
	if id == "" {
		return fmt.Errorf("%s; revoke it in the dashboard", msg)
	}
	if _, err := factory.APIKeys().DeleteApiKey(cmd.Context(), connect.NewRequest(&apikeyv1.DeleteApiKeyRequest{Id: id})); err != nil {
		return fmt.Errorf("%s, and revoking it failed (%v); revoke key %s now", msg, cmdutil.MapError(err), id)
	}
	return fmt.Errorf("%s; it was revoked. Upgrade the gateway, or create the key without --expires", msg)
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
		{"Permissions", item.PermissionMode},
		{"Scopes", strings.Join(item.Scopes, ", ")},
		{"Calls this month", fmt.Sprint(item.RequestsMonth)},
		{"Last used", item.LastUsedAt},
		{"Created", item.CreatedAt},
		{"Updated", item.UpdatedAt},
		{"Expires", expiryLabel(item)},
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
		{"Expires", expiryLabel(result.APIKey)},
		{"Secret", result.Secret},
		{"Note", result.Note},
	})
	return nil
}

func newAPIKeyView(item *apikeyv1.ApiKey) apiKeyView {
	if item == nil {
		return apiKeyView{}
	}
	permissions := item.GetPermissions()
	mode := "all"
	if permissions != nil {
		switch permissions.Mode {
		case apikeyv1.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_READ_ONLY:
			mode = "read-only"
		case apikeyv1.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_RESTRICTED:
			mode = "restricted"
		}
	}
	var expired bool
	if exp := item.GetExpiresAt(); exp != nil {
		expired = !exp.AsTime().After(time.Now())
	}
	return apiKeyView{
		ExpiresAt: timestampString(item.GetExpiresAt()), Expired: expired,
		PermissionMode: mode, Scopes: permissions.GetScopes(), RequestsToday: item.GetRequestsToday(), RequestsMonth: item.GetRequestsMonth(),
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

func addPermissionFlags(cmd *cobra.Command) {
	cmd.Flags().String("permissions", "all", "permission profile: all, read-only, restricted")
	cmd.Flags().StringSlice("scope", nil, "explicit resource.action scopes (requires --permissions restricted)")
}
func keyPermissionsFlags(cmd *cobra.Command, optional bool) (*apikeyv1.ApiKeyPermissions, error) {
	if optional && !cmd.Flags().Changed("permissions") && !cmd.Flags().Changed("scope") {
		return nil, nil
	}
	mode, _ := cmd.Flags().GetString("permissions")
	scopes, _ := cmd.Flags().GetStringSlice("scope")
	out := &apikeyv1.ApiKeyPermissions{Scopes: scopes}
	switch mode {
	case "all":
		out.Mode = apikeyv1.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_ALL
	case "read-only":
		out.Mode = apikeyv1.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_READ_ONLY
	case "restricted":
		out.Mode = apikeyv1.ApiKeyPermissionMode_API_KEY_PERMISSION_MODE_RESTRICTED
	default:
		return nil, fmt.Errorf("--permissions must be all, read-only, or restricted")
	}
	if mode != "restricted" && len(scopes) > 0 {
		return nil, fmt.Errorf("--scope requires --permissions restricted")
	}
	return out, nil
}
