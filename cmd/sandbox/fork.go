package sandbox

import (
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
)

func (c *Client) ForkSandbox(id, key, name string, requireReflink bool) (map[string]interface{}, error) {
	if err := c.connectReady(); err != nil {
		return nil, err
	}
	resp, err := c.rpc.ForkSandbox(c.callContext(), connect.NewRequest(&agentspb.ForkSandboxRequest{SandboxId: id, IdempotencyKey: key, Name: name, Mode: "filesystem", RequireReflink: requireReflink}))
	if err != nil {
		return nil, err
	}
	return protoMap(resp.Msg)
}

func newForkCmd() *cobra.Command {
	var key, name string
	var fast bool
	cmd := &cobra.Command{Use: "fork <sandbox-id>", Short: "Fork a sandbox filesystem into a new sandbox with networking denied", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		resp, err := newClient(cmd).ForkSandbox(args[0], key, name, fast)
		if err != nil {
			return err
		}
		if handled, err := cmdutil.PrintStructured(cmd, resp); handled || err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Fork requested: %v (operation %v, state %v)\n", resp["sandbox_id"], resp["operation_id"], resp["state"])
		suggestSandbox(cmd, stringField(resp, "sandbox_id"), stringField(resp, "state"))
		return nil
	}}
	cmd.Flags().StringVar(&key, "idempotency-key", "", "Stable request ID; reuse the same value when retrying")
	cmd.Flags().StringVar(&name, "name", "", "Child sandbox name")
	cmd.Flags().BoolVar(&fast, "require-reflink", false, "Fail if the source host cannot make a copy-on-write capture")
	_ = cmd.MarkFlagRequired("idempotency-key")
	return cmd
}
