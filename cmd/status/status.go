// Package status implements the `evs status` environment summary.
package status

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	gatewayv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/gateway/v1"
	providersv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/providers/v1"
	"github.com/spf13/cobra"
)

type line struct {
	Name   string `json:"name" yaml:"name"`
	Status string `json:"status" yaml:"status"`
	Value  string `json:"value,omitempty" yaml:"value,omitempty"`
	Reason string `json:"reason,omitempty" yaml:"reason,omitempty"`
}

// New creates the `evs status` command.
func New() *cobra.Command {
	command := &cobra.Command{
		Use: "status", Short: "Show Everstack account and runtime status", Args: cobra.NoArgs,
		SilenceUsage: true, SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return run(cmd)
		},
	}
	return command
}

func run(cmd *cobra.Command) error {
	factory, session, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	if err != nil {
		// Every other row needs a working credential, so report the cause
		// once instead of repeating it on each row.
		lines := []line{unavailable("Logged in", err.Error())}
		for _, name := range []string{"Organization", "API endpoint", "Configured providers", "Model routing", "Agents", "Running sandboxes"} {
			lines = append(lines, skipped(name))
		}
		return print(cmd, lines)
	}

	lines := make([]line, 0, 7)
	identity, identityErr := factory.Whoami(cmd.Context())
	if errors.Is(identityErr, client.ErrNoUserSession) {
		org := session.OrgID
		if org == "" {
			org = "set by the API key"
		}
		lines = append(lines, available("Logged in", "with an API key"), available("Organization", org))
	} else if identityErr != nil {
		lines = append(lines, unavailable("Logged in", identityErr.Error()), unavailable("Organization", identityErr.Error()))
	} else {
		who := identity.Email
		if who == "" {
			who = identity.UserID
		}
		org := identity.OrgSlug
		if org == "" {
			org = identity.OrgID
		}
		if org == "" {
			org = session.OrgID
		}
		lines = append(lines, available("Logged in", who), available("Organization", org))
	}
	lines = append(lines, available("API endpoint", session.APIURL))
	lines = append(lines, providerLine(cmd, factory), modelLine(cmd, factory), agentLine(cmd, factory), sandboxLine(cmd, factory))
	return print(cmd, lines)
}

func providerLine(cmd *cobra.Command, factory *client.Factory) line {
	resp, err := factory.Providers().ListConfiguredProviders(cmd.Context(), connect.NewRequest(&providersv1.ListConfiguredProvidersRequest{}))
	if err != nil {
		return unavailable("Configured providers", cmdutil.MapError(err).Error())
	}
	count := 0
	for _, provider := range resp.Msg.GetProviders() {
		if provider.GetIsConfigured() {
			count++
		}
	}
	return available("Configured providers", fmt.Sprint(count))
}

func modelLine(cmd *cobra.Command, factory *client.Factory) line {
	resp, err := factory.Gateway().ListModels(cmd.Context(), connect.NewRequest(&gatewayv1.ListModelsRequest{}))
	if err != nil {
		return unavailable("Model routing", cmdutil.MapError(err).Error())
	}
	count := 0
	for _, provider := range resp.Msg.GetProviders() {
		count += len(provider.GetModels())
	}
	value := "no routes"
	if count > 0 {
		value = fmt.Sprintf("available (%d routes)", count)
	}
	return available("Model routing", value)
}

func agentLine(cmd *cobra.Command, factory *client.Factory) line {
	count := 0
	err := cmdutil.Paginate(int32(100), func(limit, offset int32) ([]*agentsv1.AgentDefinition, error) {
		resp, callErr := factory.Agents().ListAgents(cmd.Context(), connect.NewRequest(&agentsv1.ListAgentsRequest{Limit: &limit, Offset: &offset, IncludeHidden: true}))
		if callErr != nil {
			return nil, callErr
		}
		return resp.Msg.GetAgents(), nil
	}, func(*agentsv1.AgentDefinition) bool {
		count++
		return true
	})
	if err != nil {
		return unavailable("Agents", err.Error())
	}
	return available("Agents", fmt.Sprint(count))
}

func sandboxLine(cmd *cobra.Command, factory *client.Factory) line {
	status := agentsv1.SandboxStatus_SANDBOX_STATUS_RUNNING
	count := 0
	err := cmdutil.Paginate(int32(100), func(limit, offset int32) ([]*agentsv1.SandboxInstance, error) {
		resp, callErr := factory.Sandbox().ListSandboxInstances(cmd.Context(), connect.NewRequest(&agentsv1.ListSandboxInstancesRequest{Status: &status, Limit: &limit, Offset: &offset}))
		if callErr != nil {
			return nil, callErr
		}
		return resp.Msg.GetInstances(), nil
	}, func(*agentsv1.SandboxInstance) bool {
		count++
		return true
	})
	if err != nil {
		return unavailable("Running sandboxes", err.Error())
	}
	return available("Running sandboxes", fmt.Sprint(count))
}

func print(cmd *cobra.Command, lines []line) error {
	result := struct {
		Lines []line `json:"lines" yaml:"lines"`
	}{Lines: lines}
	if printed, err := cmdutil.PrintStructured(cmd, result); printed {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(lines))
	for _, item := range lines {
		value := item.Value
		switch item.Status {
		case "unavailable":
			value = "unavailable: " + item.Reason
		case "skipped":
			value = "-"
		}
		rows = append(rows, []string{item.Name, value})
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Everstack status")
	printer.Table([]string{"CHECK", "VALUE"}, rows)
	return nil
}

func available(name, value string) line { return line{Name: name, Status: "ok", Value: value} }
func unavailable(name, reason string) line {
	return line{Name: name, Status: "unavailable", Reason: reason}
}
func skipped(name string) line {
	return line{Name: name, Status: "skipped", Reason: "not checked without a login"}
}
