package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func printRecovery(cmd *cobra.Command, msg proto.Message) error {
	data, err := protoMap(msg)
	if err != nil {
		return err
	}
	if handled, err := cmdutil.PrintStructured(cmd, data); handled || err != nil {
		return err
	}
	b, err := (protojson.MarshalOptions{Indent: "  ", UseProtoNames: true}).Marshal(msg)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(b))
	return err
}
func (c *Client) waitRecovery(ctx context.Context, op *agentspb.SandboxRecoveryOperation) (*agentspb.SandboxRecoveryOperation, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		switch op.State {
		case "completed", "running":
			return op, nil
		case "failed", "error", "terminated":
			return nil, fmt.Errorf("recovery operation %s ended in %s (%s)", op.OperationId, op.State, op.ErrorCode)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
		resp, err := c.rpc.GetSandboxRecoveryOperation(ctx, connect.NewRequest(&agentspb.GetSandboxRecoveryOperationRequest{OperationId: op.OperationId}))
		if err != nil {
			return nil, err
		}
		op = resp.Msg
	}
}
func newCheckpointsCmd() *cobra.Command {
	root := &cobra.Command{Use: "checkpoints", Short: "Capture and restore full filesystem recovery points"}
	var captureKey string
	var retention time.Duration
	var waitCapture bool
	capture := &cobra.Command{Use: "capture <sandbox-id>", Short: "Capture a durable filesystem recovery point", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c := newClient(cmd)
		if err := c.connectReady(); err != nil {
			return err
		}
		if retention < 0 || retention%time.Second != 0 {
			return errors.New("retention must be a nonnegative whole number of seconds")
		}
		resp, err := c.rpc.CaptureSandboxCheckpoint(cmd.Context(), connect.NewRequest(&agentspb.CaptureSandboxCheckpointRequest{SandboxId: args[0], IdempotencyKey: captureKey, RetentionSeconds: int64(retention / time.Second)}))
		if err != nil {
			return err
		}
		op := resp.Msg
		if waitCapture {
			progress := cmdutil.StartProgress(cmd, "Capturing sandbox checkpoint")
			op, err = c.waitRecovery(cmd.Context(), op)
			progress.Stop()
			if err != nil {
				return err
			}
		}
		return printRecovery(cmd, op)
	}}
	capture.Flags().StringVar(&captureKey, "idempotency-key", "", "Stable request ID to reuse on retry")
	_ = capture.MarkFlagRequired("idempotency-key")
	capture.Flags().DurationVar(&retention, "retention", 0, "Retention, such as 24h (zero uses the tier default)")
	capture.Flags().BoolVar(&waitCapture, "wait", false, "Wait until the recovery point is durable")
	list := &cobra.Command{Use: "list [sandbox-id]", Short: "List retained filesystem recovery points", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c := newClient(cmd)
		if err := c.connectReady(); err != nil {
			return err
		}
		id := ""
		if len(args) > 0 {
			id = args[0]
		}
		resp, err := c.rpc.ListSandboxCheckpoints(cmd.Context(), connect.NewRequest(&agentspb.ListSandboxCheckpointsRequest{SandboxId: id}))
		if err != nil {
			return err
		}
		return printRecovery(cmd, resp.Msg)
	}}
	del := &cobra.Command{Use: "delete <checkpoint-id>", Short: "Delete a recovery point; in-progress restores keep their references", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c := newClient(cmd)
		if err := c.connectReady(); err != nil {
			return err
		}
		resp, err := c.rpc.DeleteSandboxCheckpoint(cmd.Context(), connect.NewRequest(&agentspb.DeleteSandboxCheckpointRequest{CheckpointId: args[0]}))
		if err != nil {
			return err
		}
		return printRecovery(cmd, resp.Msg)
	}}
	var restoreKey, name string
	var waitRestore bool
	restore := &cobra.Command{Use: "restore <checkpoint-id>", Short: "Restore into a new sandbox with networking denied", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c := newClient(cmd)
		if err := c.connectReady(); err != nil {
			return err
		}
		resp, err := c.rpc.RestoreSandboxCheckpoint(cmd.Context(), connect.NewRequest(&agentspb.RestoreSandboxCheckpointRequest{CheckpointId: args[0], IdempotencyKey: restoreKey, Name: name}))
		if err != nil {
			return err
		}
		op := resp.Msg
		if waitRestore {
			progress := cmdutil.StartProgress(cmd, "Restoring sandbox checkpoint")
			op, err = c.waitRecovery(cmd.Context(), op)
			progress.Stop()
			if err != nil {
				return err
			}
		}
		return printRecovery(cmd, op)
	}}
	restore.Flags().StringVar(&restoreKey, "idempotency-key", "", "Stable request ID to reuse on retry")
	_ = restore.MarkFlagRequired("idempotency-key")
	restore.Flags().StringVar(&name, "name", "", "Child sandbox name")
	restore.Flags().BoolVar(&waitRestore, "wait", false, "Wait for the restored sandbox")
	operation := &cobra.Command{Use: "operation <operation-id>", Short: "Read durable recovery operation status", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		c := newClient(cmd)
		if err := c.connectReady(); err != nil {
			return err
		}
		resp, err := c.rpc.GetSandboxRecoveryOperation(cmd.Context(), connect.NewRequest(&agentspb.GetSandboxRecoveryOperationRequest{OperationId: args[0]}))
		if err != nil {
			return err
		}
		return printRecovery(cmd, resp.Msg)
	}}
	estimate := &cobra.Command{Use: "estimate", Short: "Show this month's recovery cost estimate (no customer charges)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		c := newClient(cmd)
		if err := c.connectReady(); err != nil {
			return err
		}
		resp, err := c.rpc.EstimateSandboxRecoveryCost(cmd.Context(), connect.NewRequest(&agentspb.EstimateSandboxRecoveryCostRequest{}))
		if err != nil {
			return err
		}
		return printRecovery(cmd, resp.Msg)
	}}
	policy := &cobra.Command{Use: "policy <sandbox-id>", Short: "Show backup settings, or apply a complete policy JSON file", Args: cobra.ExactArgs(1)}
	var file string
	policy.Flags().StringVar(&file, "file", "", "Complete SandboxBackupPolicy JSON file to apply")
	policy.RunE = func(cmd *cobra.Command, args []string) error {
		c := newClient(cmd)
		if err := c.connectReady(); err != nil {
			return err
		}
		if file == "" {
			resp, err := c.rpc.GetSandboxBackupSettings(cmd.Context(), connect.NewRequest(&agentspb.GetSandboxBackupSettingsRequest{SandboxId: args[0]}))
			if err != nil {
				return err
			}
			return printRecovery(cmd, resp.Msg)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		p := &agentspb.SandboxBackupPolicy{}
		if err = protojson.Unmarshal(raw, p); err != nil {
			return err
		}
		resp, err := c.rpc.UpdateSandboxBackupPolicy(cmd.Context(), connect.NewRequest(&agentspb.UpdateSandboxBackupPolicyRequest{SandboxId: args[0], Policy: p}))
		if err != nil {
			return err
		}
		return printRecovery(cmd, resp.Msg)
	}
	root.AddCommand(capture, list, del, restore, operation, estimate, policy)
	return root
}
