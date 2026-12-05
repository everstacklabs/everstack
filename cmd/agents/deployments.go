package agents

import (
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type deploymentView struct {
	ID        string `json:"id" yaml:"id"`
	AgentID   string `json:"agent_id" yaml:"agent_id"`
	Name      string `json:"name" yaml:"name"`
	Version   int32  `json:"version" yaml:"version"`
	Status    string `json:"status" yaml:"status"`
	CreatedAt string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
}

type deploymentKeyView struct {
	ID         string `json:"id" yaml:"id"`
	Name       string `json:"name" yaml:"name"`
	Prefix     string `json:"prefix" yaml:"prefix"`
	Active     bool   `json:"active" yaml:"active"`
	ExpiresAt  string `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	LastUsedAt string `json:"last_used_at,omitempty" yaml:"last_used_at,omitempty"`
}

func newDeploymentsCmd(options *connectionOptions) *cobra.Command {
	group := &cobra.Command{Use: "deployments", Short: "Manage agent API deployments"}
	group.AddCommand(
		newDeploymentCreateCmd(options),
		newDeploymentsListCmd(options),
		newDeploymentGetCmd(options),
		newDeploymentUpdateCmd(options),
		newDeploymentKeysCmd(options),
	)
	return group
}

func newDeploymentsListCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "list <agent>", Short: "List deployments for an agent", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			items := make([]deploymentView, 0)
			err = cmdutil.Paginate(managementPageSize, func(limit, offset int32) ([]*agentsv1.AgentDeployment, error) {
				resp, callErr := factory.Agents().ListDeployments(cmd.Context(), connect.NewRequest(&agentsv1.ListDeploymentsRequest{AgentId: agent.GetId(), Limit: limit, Offset: offset}))
				if callErr != nil {
					return nil, callErr
				}
				return resp.Msg.GetDeployments(), nil
			}, func(item *agentsv1.AgentDeployment) bool {
				items = append(items, makeDeploymentView(item))
				return true
			})
			if err != nil {
				return err
			}
			return printDeployments(cmd, items)
		},
	}
}

func newDeploymentGetCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "get <id>", Short: "Get an agent deployment", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			resp, err := factory.Agents().GetDeployment(cmd.Context(), connect.NewRequest(&agentsv1.GetDeploymentRequest{Id: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printDeployments(cmd, []deploymentView{makeDeploymentView(resp.Msg.GetDeployment())})
		},
	}
}

func newDeploymentKeysCmd(options *connectionOptions) *cobra.Command {
	group := &cobra.Command{Use: "keys", Short: "Manage deployment keys"}
	group.AddCommand(newDeploymentKeysListCmd(options), newDeploymentKeyCreateCmd(options), newDeploymentKeyRevokeCmd(options))
	return group
}

func newDeploymentKeysListCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "list <deployment-id>", Short: "List deployment keys", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			resp, err := factory.Agents().ListDeploymentKeys(cmd.Context(), connect.NewRequest(&agentsv1.ListDeploymentKeysRequest{DeploymentId: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			items := make([]deploymentKeyView, 0, len(resp.Msg.GetKeys()))
			for _, key := range resp.Msg.GetKeys() {
				items = append(items, makeDeploymentKeyView(key))
			}
			if printed, err := cmdutil.PrintStructured(cmd, items); printed {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			for _, item := range items {
				rows = append(rows, []string{item.ID, item.Name, item.Prefix, fmt.Sprint(item.Active), item.ExpiresAt, item.LastUsedAt})
			}
			printer.Table([]string{"ID", "NAME", "PREFIX", "ACTIVE", "EXPIRES", "LAST USED"}, rows)
			return nil
		},
	}
}

func newDeploymentKeyCreateCmd(options *connectionOptions) *cobra.Command {
	var name string
	var expires string
	command := &cobra.Command{
		Use: "create <deployment-id>", Short: "Create a deployment key", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			request := &agentsv1.CreateDeploymentKeyRequest{DeploymentId: args[0], Name: name}
			if expires != "" {
				parsed, err := time.Parse(time.RFC3339, expires)
				if err != nil {
					return fmt.Errorf("parse --expires: use RFC3339: %w", err)
				}
				request.ExpiresAt = timestamppb.New(parsed)
			}
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			resp, err := factory.Agents().CreateDeploymentKey(cmd.Context(), connect.NewRequest(request))
			if err != nil {
				return cmdutil.MapError(err)
			}
			key := makeDeploymentKeyView(resp.Msg.GetKey())
			result := struct {
				deploymentKeyView `yaml:",inline"`
				Key               string `json:"key" yaml:"key"`
			}{deploymentKeyView: key, Key: resp.Msg.GetRawKey()}
			if printed, err := cmdutil.PrintStructured(cmd, result); printed {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created deployment key %s (%s)\nKey: %s\n", key.Name, key.ID, result.Key)
			return nil
		},
	}
	command.Flags().StringVar(&name, "name", "", "key name (required)")
	command.Flags().StringVar(&expires, "expires", "", "expiration time in RFC3339 format")
	_ = command.MarkFlagRequired("name")
	return command
}

func newDeploymentKeyRevokeCmd(options *connectionOptions) *cobra.Command {
	return &cobra.Command{
		Use: "revoke <key-id>", Short: "Revoke a deployment key", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Revoke deployment key %q?", args[0])) {
				return nil
			}
			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			_, err = factory.Agents().RevokeDeploymentKey(cmd.Context(), connect.NewRequest(&agentsv1.RevokeDeploymentKeyRequest{KeyId: args[0]}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			result := map[string]any{"id": args[0], "revoked": true}
			if printed, err := cmdutil.PrintStructured(cmd, result); printed {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Revoked deployment key %s\n", args[0])
			return nil
		},
	}
}

func makeDeploymentView(item *agentsv1.AgentDeployment) deploymentView {
	return deploymentView{ID: item.GetId(), AgentID: item.GetAgentId(), Name: item.GetName(), Version: item.GetVersion(), Status: item.GetStatus(), CreatedAt: timestamp(item.GetCreatedAt())}
}

func makeDeploymentKeyView(item *agentsv1.DeploymentKey) deploymentKeyView {
	return deploymentKeyView{ID: item.GetId(), Name: item.GetName(), Prefix: item.GetKeyPrefix(), Active: item.GetIsActive(), ExpiresAt: timestamp(item.GetExpiresAt()), LastUsedAt: timestamp(item.GetLastUsedAt())}
}

func printDeployments(cmd *cobra.Command, items []deploymentView) error {
	if printed, err := cmdutil.PrintStructured(cmd, items); printed {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(items))
	for _, item := range items {
		rows = append(rows, []string{item.ID, item.Name, fmt.Sprint(item.Version), item.Status, item.CreatedAt})
	}
	printer.Table([]string{"ID", "NAME", "VERSION", "STATUS", "CREATED"}, rows)
	return nil
}

func timestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().Format(time.RFC3339)
}
