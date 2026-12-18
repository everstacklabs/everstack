package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/everstacklabs/everstack/internal/cli/output"
	agentspb "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const defaultWaitTimeout = 2 * time.Minute

func newWaitCmd() *cobra.Command {
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "wait <sandbox-id>",
		Short: "Wait for a sandbox to be running without starting or recreating it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if timeout <= 0 {
				return fmt.Errorf("--wait-timeout must be positive")
			}
			id := args[0]
			if err := waitForSandbox(cmd, newClient(cmd), id, timeout, false); err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, map[string]string{"id": id, "status": "running"}); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Sandbox %s is running.\n", id)
			cmdutil.Next(cmd, "sandbox", "ssh", id)
			return nil
		},
	}
	cmd.Flags().DurationVar(&timeout, "wait-timeout", defaultWaitTimeout, "maximum time to wait for startup")
	return cmd
}

type startupOptions struct {
	wait         bool
	timeout      time.Duration
	noSSH        bool
	identityFile string
}

func createAndWait(cmd *cobra.Command, payload map[string]any, opts startupOptions) error {
	if opts.timeout <= 0 {
		return fmt.Errorf("--wait-timeout must be positive")
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	interactive := cmdutil.Interactive(cmd)
	if !cmd.Flags().Changed("wait") {
		opts.wait = interactive
	}
	started := time.Now()
	c := newClient(cmd)
	resp, err := c.CreateSandbox(payload)
	if err != nil {
		return err
	}
	id := stringField(resp, "id")
	status := sandboxStatusValue(resp)
	if printer.Format == output.FormatTable {
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "Sandbox created: %s\n", id)
		if name := stringField(resp, "name"); interactive && name != "" {
			fmt.Fprintf(out, "Name: %q\n", name)
		}
		fmt.Fprintf(out, "Session ID: %s\n", stringField(resp, "session_id", "sessionId"))
		if !interactive || (!opts.wait && !running(status)) {
			fmt.Fprintf(out, "Status: %s\n", stringField(resp, "status"))
		}
		fmt.Fprintf(out, "Backend: %s\n", stringField(resp, "backend"))
	}
	if opts.wait && id == "" {
		return errors.New("create returned no sandbox ID to check")
	}
	if opts.wait && !running(status) {
		if terminal(status) {
			suggestSandbox(cmd, id, status)
			return fmt.Errorf("sandbox %s ended startup in state %s", id, status)
		}
		if err := waitForSandbox(cmd, c, id, opts.timeout, true); err != nil {
			return err
		}
		status = "running"
		resp["status"] = status
		if !interactive && printer.Format == output.FormatTable {
			fmt.Fprintln(cmd.OutOrStdout(), "Sandbox is running.")
		}
	}
	switch printer.Format {
	case output.FormatJSON:
		return printer.JSON(resp)
	case output.FormatYAML:
		return printer.YAML(resp)
	}
	if interactive && running(status) {
		fmt.Fprintf(cmd.OutOrStdout(), "✓ Sandbox is running (%.1fs)\n", time.Since(started).Seconds())
		// Never consume a pipe or attach after an explicit detach, even
		// when the create response was already running.
		stdin, ok := cmd.InOrStdin().(*os.File)
		if opts.wait && !opts.noSSH && ok && term.IsTerminal(int(stdin.Fd())) {
			fmt.Fprintln(cmd.ErrOrStderr(), "Opening shell…")
			auth, err := signShellAuth(id, opts.identityFile)
			if err == nil {
				err = runWebSocketShell(cmd, c.baseURL, id, stringField(resp, "session_id", "sessionId"), auth, opts.identityFile)
			}
			if err != nil {
				var exit *cmdutil.ExitCodeError
				if errors.As(err, &exit) {
					return err
				}
				if errors.Is(err, errSandboxGone) {
					cmdutil.Next(cmd, "sandbox", "get", id)
					return err
				}
				cmdutil.Next(cmd, "sandbox", "ssh", id)
				return fmt.Errorf("sandbox %s was created, but the shell failed: %w", id, err)
			}
			return nil
		}
	}
	suggestSandbox(cmd, id, status)
	return nil
}

func running(state string) bool {
	return state == "started" || state == "running" || state == "idle"
}

func terminal(state string) bool {
	switch state {
	case "failed", "error", "stopping", "stopped", "sleeping", "archiving", "archived", "destroying", "destroyed", "deleting", "deleted", "terminated":
		return true
	}
	return false
}

func suggestSandbox(cmd *cobra.Command, id, state string) {
	switch {
	case running(state):
		cmdutil.Next(cmd, "sandbox", "ssh", id)
	case state == "stopped" || state == "sleeping":
		cmdutil.Next(cmd, "sandbox", "start", id)
	case terminal(state):
		cmdutil.Next(cmd, "sandbox", "events", id)
	default:
		cmdutil.Next(cmd, "sandbox", "wait", id)
	}
}

// The public lifecycle can be more precise than the legacy status enum.
func startupState(inst *agentspb.SandboxInstance) string {
	if state := inst.GetState(); state != "" {
		return state
	}
	if state := inst.GetRuntimeState(); state != "" {
		return state
	}
	return strings.ToLower(strings.TrimPrefix(inst.GetStatus().String(), "SANDBOX_STATUS_"))
}

func waitForSandbox(cmd *cobra.Command, c *Client, id string, timeout time.Duration, created bool) error {
	if err := c.connectReady(); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if cmdutil.Interactive(cmd) {
		fmt.Fprintln(cmd.ErrOrStderr(), "Press Ctrl+C to leave startup running in the background.")
	}
	progress := cmdutil.StartProgress(cmd, "Checking sandbox status")
	state, err := c.pollStartup(ctx, id, created, progress)
	progress.Stop()
	if err != nil && errors.Is(ctx.Err(), context.Canceled) {
		fmt.Fprintf(cmd.ErrOrStderr(), "Stopped waiting for sandbox %s.\n", id)
		cmdutil.Next(cmd, "sandbox", "wait", id)
		return &cmdutil.ExitCodeError{Code: 130}
	}
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		cmdutil.Next(cmd, "sandbox", "get", id)
		return fmt.Errorf("timed out after %s waiting for sandbox %s (last status: %s)", timeout, id, state)
	}
	if err != nil {
		cmdutil.Next(cmd, "sandbox", "get", id)
		return fmt.Errorf("checking sandbox %s: %w", id, cmdutil.MapError(err))
	}
	if !running(state) {
		suggestSandbox(cmd, id, state)
		return fmt.Errorf("sandbox %s ended startup in state %s", id, state)
	}
	return nil
}

func (c *Client) pollStartup(ctx context.Context, id string, created bool, progress *cmdutil.Progress) (string, error) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	state := "unknown"
	for retries := 0; ; {
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-timer.C:
		}
		resp, err := c.rpc.GetSandboxInstance(ctx, connect.NewRequest(&agentspb.GetSandboxInstanceRequest{
			TenantId: c.tenantID, SandboxId: id,
		}))
		if err != nil {
			code := connect.CodeOf(err)
			// A fresh create can briefly be invisible on another replica.
			retryable := code == connect.CodeUnavailable || code == connect.CodeDeadlineExceeded || (created && code == connect.CodeNotFound)
			if !retryable || retries >= 4 {
				return state, err
			}
			progress.Update("Retrying sandbox status check")
			timer.Reset(time.Second << retries)
			retries++
			continue
		}
		retries = 0
		created = false
		inst := resp.Msg.GetInstance()
		if inst == nil {
			return state, errors.New("empty sandbox response")
		}
		state = startupState(inst)
		if (state == "sleeping" || state == "stopped") && inst.GetDesiredState() == "running" {
			// Revive accepts the request before the reconciler starts the VM.
			state = "starting"
		}
		if running(state) || terminal(state) {
			return state, nil
		}
		switch state {
		case "pending":
			progress.Update("Sandbox startup pending")
		case "creating", "provisioning", "starting", "restoring", "reviving":
			progress.Update(strings.ToUpper(state[:1]) + state[1:] + " sandbox")
		default:
			state = "unknown"
			progress.Update("Waiting for sandbox startup")
		}
		timer.Reset(time.Second)
	}
}
