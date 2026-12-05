package agents

import (
	"fmt"
	"net/url"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/spf13/cobra"
)

type deploymentMutationView struct {
	ID                     string `json:"id" yaml:"id"`
	AgentID                string `json:"agent_id" yaml:"agent_id"`
	Name                   string `json:"name" yaml:"name"`
	Version                int32  `json:"version" yaml:"version"`
	Status                 string `json:"status" yaml:"status"`
	Description            string `json:"description,omitempty" yaml:"description,omitempty"`
	Changelog              string `json:"changelog,omitempty" yaml:"changelog,omitempty"`
	RateLimitRPM           int32  `json:"rate_limit_rpm" yaml:"rate_limit_rpm"`
	MaxConcurrentSessions  int32  `json:"max_concurrent_sessions" yaml:"max_concurrent_sessions"`
	MaxTurnsPerSession     int32  `json:"max_turns_per_session" yaml:"max_turns_per_session"`
	SessionTimeoutSeconds  int32  `json:"session_timeout_seconds" yaml:"session_timeout_seconds"`
	DisableSessionTracking bool   `json:"disable_session_tracking" yaml:"disable_session_tracking"`
	CreatedAt              string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt              string `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type deploymentCreateView struct {
	deploymentMutationView `yaml:",inline"`
	InvokeURL              string `json:"invoke_url" yaml:"invoke_url"`
	KeyCommand             string `json:"key_command" yaml:"key_command"`
}

func newDeploymentCreateCmd(options *connectionOptions) *cobra.Command {
	var (
		name                   string
		description            string
		changelog              string
		rateLimitRPM           int32
		maxConcurrentSessions  int32
		maxTurnsPerSession     int32
		sessionTimeoutSeconds  int32
		disableSessionTracking bool
	)
	command := &cobra.Command{
		Use:   "create <agent>",
		Short: "Deploy an agent as an API",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			for flagName, value := range map[string]int32{
				"rate-limit-rpm":          rateLimitRPM,
				"max-concurrent-sessions": maxConcurrentSessions,
				"max-turns-per-session":   maxTurnsPerSession,
				"session-timeout-seconds": sessionTimeoutSeconds,
			} {
				if cmd.Flags().Changed(flagName) && value < 1 {
					return fmt.Errorf("--%s must be greater than zero", flagName)
				}
			}

			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			agent, err := resolveAgent(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Agents().DeployAgent(cmd.Context(), connect.NewRequest(&agentsv1.DeployAgentRequest{
				AgentId:                agent.GetId(),
				Name:                   name,
				Description:            description,
				Changelog:              changelog,
				RateLimitRpm:           rateLimitRPM,
				MaxConcurrentSessions:  maxConcurrentSessions,
				MaxTurnsPerSession:     maxTurnsPerSession,
				SessionTimeoutSeconds:  sessionTimeoutSeconds,
				DisableSessionTracking: disableSessionTracking,
			}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			deployment := resp.Msg.GetDeployment()
			view := deploymentCreateView{
				deploymentMutationView: makeDeploymentMutationView(deployment),
				InvokeURL:              deploymentInvokeURL(factory.APIURL(), deployment.GetAgentId()),
				KeyCommand:             fmt.Sprintf("evs agents deployments keys create %s --name <name>", deployment.GetId()),
			}
			if printed, err := cmdutil.PrintStructured(cmd, view); printed {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FIELD", "VALUE"}, [][]string{
				{"ID", view.ID},
				{"Agent ID", view.AgentID},
				{"Name", view.Name},
				{"Status", view.Status},
				{"Invoke URL", view.InvokeURL},
				{"Create key", view.KeyCommand},
			})
			return nil
		},
	}
	flags := command.Flags()
	flags.StringVar(&name, "name", "", "deployment name (default: agent name and version)")
	flags.StringVar(&description, "description", "", "deployment description")
	flags.StringVar(&changelog, "changelog", "", "deployment changelog")
	flags.Int32Var(&rateLimitRPM, "rate-limit-rpm", 0, "requests per minute limit")
	flags.Int32Var(&maxConcurrentSessions, "max-concurrent-sessions", 0, "maximum concurrent sessions")
	flags.Int32Var(&maxTurnsPerSession, "max-turns-per-session", 0, "maximum turns per session")
	flags.Int32Var(&sessionTimeoutSeconds, "session-timeout-seconds", 0, "session timeout in seconds")
	flags.BoolVar(&disableSessionTracking, "disable-session-tracking", false, "do not create session history for invocations")
	return command
}

func newDeploymentUpdateCmd(options *connectionOptions) *cobra.Command {
	var (
		status                 string
		rateLimitRPM           int32
		maxConcurrentSessions  int32
		maxTurnsPerSession     int32
		sessionTimeoutSeconds  int32
		disableSessionTracking bool
	)
	command := &cobra.Command{
		Use:   "update <deployment-id>",
		Short: "Update an agent API deployment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := false
			request := &agentsv1.UpdateDeploymentRequest{Id: args[0]}
			if cmd.Flags().Changed("status") {
				if status != "active" && status != "paused" {
					return fmt.Errorf("--status must be active or paused")
				}
				request.Status = status
				changed = true
			}
			for flagName, target := range map[string]*int32{
				"rate-limit-rpm":          &request.RateLimitRpm,
				"max-concurrent-sessions": &request.MaxConcurrentSessions,
				"max-turns-per-session":   &request.MaxTurnsPerSession,
				"session-timeout-seconds": &request.SessionTimeoutSeconds,
			} {
				if !cmd.Flags().Changed(flagName) {
					continue
				}
				value, err := cmd.Flags().GetInt32(flagName)
				if err != nil {
					return err
				}
				if value < 1 {
					return fmt.Errorf("--%s must be greater than zero", flagName)
				}
				*target = value
				changed = true
			}
			if cmd.Flags().Changed("disable-session-tracking") {
				request.DisableSessionTracking = ptr(disableSessionTracking)
				changed = true
			}
			if !changed {
				return fmt.Errorf("at least one update flag is required")
			}

			factory, err := requireFactory(*options)
			if err != nil {
				return err
			}
			resp, err := factory.Agents().UpdateDeployment(cmd.Context(), connect.NewRequest(request))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printDeploymentMutation(cmd, makeDeploymentMutationView(resp.Msg.GetDeployment()))
		},
	}
	flags := command.Flags()
	flags.StringVar(&status, "status", "", "deployment status: active or paused")
	flags.Int32Var(&rateLimitRPM, "rate-limit-rpm", 0, "requests per minute limit")
	flags.Int32Var(&maxConcurrentSessions, "max-concurrent-sessions", 0, "maximum concurrent sessions")
	flags.Int32Var(&maxTurnsPerSession, "max-turns-per-session", 0, "maximum turns per session")
	flags.Int32Var(&sessionTimeoutSeconds, "session-timeout-seconds", 0, "session timeout in seconds")
	flags.BoolVar(&disableSessionTracking, "disable-session-tracking", false, "disable session history for invocations")
	return command
}

func makeDeploymentMutationView(item *agentsv1.AgentDeployment) deploymentMutationView {
	return deploymentMutationView{
		ID:                     item.GetId(),
		AgentID:                item.GetAgentId(),
		Name:                   item.GetName(),
		Version:                item.GetVersion(),
		Status:                 item.GetStatus(),
		Description:            item.GetDescription(),
		Changelog:              item.GetChangelog(),
		RateLimitRPM:           item.GetRateLimitRpm(),
		MaxConcurrentSessions:  item.GetMaxConcurrentSessions(),
		MaxTurnsPerSession:     item.GetMaxTurnsPerSession(),
		SessionTimeoutSeconds:  item.GetSessionTimeoutSeconds(),
		DisableSessionTracking: item.GetDisableSessionTracking(),
		CreatedAt:              timestamp(item.GetCreatedAt()),
		UpdatedAt:              timestamp(item.GetUpdatedAt()),
	}
}

func printDeploymentMutation(cmd *cobra.Command, item deploymentMutationView) error {
	if printed, err := cmdutil.PrintStructured(cmd, item); printed {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{
		{"ID", item.ID},
		{"Name", item.Name},
		{"Status", item.Status},
		{"Rate limit RPM", fmt.Sprint(item.RateLimitRPM)},
		{"Max concurrent sessions", fmt.Sprint(item.MaxConcurrentSessions)},
		{"Max turns per session", fmt.Sprint(item.MaxTurnsPerSession)},
		{"Session timeout seconds", fmt.Sprint(item.SessionTimeoutSeconds)},
		{"Disable session tracking", fmt.Sprint(item.DisableSessionTracking)},
	})
	return nil
}

func deploymentInvokeURL(apiURL, agentID string) string {
	return strings.TrimRight(apiURL, "/") + "/v1/deploy/" + url.PathEscape(agentID) + "/invoke"
}
