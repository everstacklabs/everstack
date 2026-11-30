package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	agentsv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1"
	"github.com/everstacklabs/everstack/pkg/grpc/everstack/agents/v1/agentsconnect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type lifecycleCommandsHandler struct {
	agentsconnect.UnimplementedAgentsServiceHandler
	deployRequest *agentsv1.DeployAgentRequest
	updateRequest *agentsv1.UpdateDeploymentRequest
	steerRequest  *agentsv1.SteerSessionRequest
	sleepRequest  *agentsv1.SleepAgentRequest
	wakeRequest   *agentsv1.WakeAgentRequest
	rejectSteer   bool
	failSleep     bool
}

func (h *lifecycleCommandsHandler) ListAgents(_ context.Context, _ *connect.Request[agentsv1.ListAgentsRequest]) (*connect.Response[agentsv1.ListAgentsResponse], error) {
	return connect.NewResponse(&agentsv1.ListAgentsResponse{Agents: []*agentsv1.AgentDefinition{
		{Id: "agent-1", Name: "support-agent", Model: "test-model", Enabled: true, LifecycleMode: agentsv1.AgentLifecycleMode_AGENT_LIFECYCLE_MODE_PERSISTENT},
	}}), nil
}

func (h *lifecycleCommandsHandler) GetAgent(_ context.Context, req *connect.Request[agentsv1.GetAgentRequest]) (*connect.Response[agentsv1.GetAgentResponse], error) {
	if req.Msg.GetId() != "agent-1" {
		return nil, connect.NewError(connect.CodeNotFound, nil)
	}
	return connect.NewResponse(&agentsv1.GetAgentResponse{Agent: &agentsv1.AgentDefinition{
		Id: "agent-1", Name: "support-agent", Model: "test-model", Enabled: true, LifecycleMode: agentsv1.AgentLifecycleMode_AGENT_LIFECYCLE_MODE_PERSISTENT,
	}}), nil
}

func (h *lifecycleCommandsHandler) DeployAgent(_ context.Context, req *connect.Request[agentsv1.DeployAgentRequest]) (*connect.Response[agentsv1.DeployAgentResponse], error) {
	h.deployRequest = req.Msg
	return connect.NewResponse(&agentsv1.DeployAgentResponse{Deployment: &agentsv1.AgentDeployment{
		Id: "deployment-1", AgentId: req.Msg.GetAgentId(), Name: req.Msg.GetName(), Version: 2, Status: "active",
		Description: req.Msg.GetDescription(), Changelog: req.Msg.GetChangelog(), RateLimitRpm: req.Msg.GetRateLimitRpm(),
		MaxConcurrentSessions: req.Msg.GetMaxConcurrentSessions(), MaxTurnsPerSession: req.Msg.GetMaxTurnsPerSession(),
		SessionTimeoutSeconds: req.Msg.GetSessionTimeoutSeconds(), DisableSessionTracking: req.Msg.GetDisableSessionTracking(),
		CreatedAt: timestamppb.New(time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)),
	}}), nil
}

func (h *lifecycleCommandsHandler) UpdateDeployment(_ context.Context, req *connect.Request[agentsv1.UpdateDeploymentRequest]) (*connect.Response[agentsv1.UpdateDeploymentResponse], error) {
	h.updateRequest = req.Msg
	return connect.NewResponse(&agentsv1.UpdateDeploymentResponse{Deployment: &agentsv1.AgentDeployment{
		Id: req.Msg.GetId(), AgentId: "agent-1", Name: "support API", Version: 2, Status: req.Msg.GetStatus(),
		RateLimitRpm: req.Msg.GetRateLimitRpm(), MaxConcurrentSessions: req.Msg.GetMaxConcurrentSessions(),
		MaxTurnsPerSession: req.Msg.GetMaxTurnsPerSession(), SessionTimeoutSeconds: req.Msg.GetSessionTimeoutSeconds(),
		DisableSessionTracking: req.Msg.GetDisableSessionTracking(), CreatedAt: timestamppb.New(time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)),
	}}), nil
}

func (h *lifecycleCommandsHandler) SteerSession(_ context.Context, req *connect.Request[agentsv1.SteerSessionRequest]) (*connect.Response[agentsv1.SteerSessionResponse], error) {
	h.steerRequest = req.Msg
	if h.rejectSteer {
		return connect.NewResponse(&agentsv1.SteerSessionResponse{Accepted: false, Message: "session queue is full"}), nil
	}
	return connect.NewResponse(&agentsv1.SteerSessionResponse{Accepted: true, Message: "steer message accepted"}), nil
}

func (h *lifecycleCommandsHandler) SleepAgent(_ context.Context, req *connect.Request[agentsv1.SleepAgentRequest]) (*connect.Response[agentsv1.SleepAgentResponse], error) {
	h.sleepRequest = req.Msg
	if h.failSleep {
		return connect.NewResponse(&agentsv1.SleepAgentResponse{Success: false, Message: "agent stayed awake"}), nil
	}
	return connect.NewResponse(&agentsv1.SleepAgentResponse{Success: true, Message: "agent is sleeping"}), nil
}

func (h *lifecycleCommandsHandler) WakeAgent(_ context.Context, req *connect.Request[agentsv1.WakeAgentRequest]) (*connect.Response[agentsv1.WakeAgentResponse], error) {
	h.wakeRequest = req.Msg
	return connect.NewResponse(&agentsv1.WakeAgentResponse{Agent: &agentsv1.AgentDefinition{
		Id: req.Msg.GetAgentId(), Name: "support-agent", Model: "test-model", Enabled: true,
		LifecycleMode:   agentsv1.AgentLifecycleMode_AGENT_LIFECYCLE_MODE_PERSISTENT,
		LifecycleStatus: agentsv1.AgentLifecycleStatus_AGENT_LIFECYCLE_STATUS_IDLE,
	}}), nil
}

func newLifecycleCommandsTestCommand(t *testing.T, handler *lifecycleCommandsHandler) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	mux := http.NewServeMux()
	path, connectHandler := agentsconnect.NewAgentsServiceHandler(handler)
	mux.Handle(path, connectHandler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	root := &cobra.Command{Use: "evs", SilenceUsage: true, SilenceErrors: true}
	cmdutil.AddGlobalFlags(root)
	group := &cobra.Command{Use: "agents"}
	options := &connectionOptions{apiURL: server.URL, apiKey: "test-key", command: group}
	group.AddCommand(ManagementCommands(options)...)
	root.AddCommand(group)
	buffer := &bytes.Buffer{}
	root.SetOut(buffer)
	root.SetErr(buffer)
	return root, buffer
}

func executeLifecycleCommand(t *testing.T, handler *lifecycleCommandsHandler, args ...string) string {
	t.Helper()
	root, output := newLifecycleCommandsTestCommand(t, handler)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute() error = %v\n%s", err, output.String())
	}
	return output.String()
}

func decodeJSONObject(t *testing.T, output string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(output), &value); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, output)
	}
	return value
}

func TestDeploymentCreateRequestAndOutput(t *testing.T) {
	for _, outputFormat := range []string{"table", "json"} {
		t.Run(outputFormat, func(t *testing.T) {
			handler := &lifecycleCommandsHandler{}
			args := []string{"agents", "deployments", "create", "support-agent", "--name", "support API", "--description", "public endpoint", "--changelog", "second version", "--rate-limit-rpm", "90", "--max-concurrent-sessions", "7", "--max-turns-per-session", "12", "--session-timeout-seconds", "240", "--disable-session-tracking"}
			if outputFormat == "json" {
				args = append(args, "-o", "json")
			}
			output := executeLifecycleCommand(t, handler, args...)
			request := handler.deployRequest
			if request == nil || request.GetAgentId() != "agent-1" || request.GetName() != "support API" || request.GetDescription() != "public endpoint" || request.GetChangelog() != "second version" || request.GetRateLimitRpm() != 90 || request.GetMaxConcurrentSessions() != 7 || request.GetMaxTurnsPerSession() != 12 || request.GetSessionTimeoutSeconds() != 240 || !request.GetDisableSessionTracking() {
				t.Fatalf("DeployAgent request = %+v", request)
			}
			if outputFormat == "json" {
				got := decodeJSONObject(t, output)
				if got["id"] != "deployment-1" || got["invoke_url"] == "" || got["key_command"] != "evs agents deployments keys create deployment-1 --name <name>" {
					t.Fatalf("JSON output = %#v", got)
				}
			} else {
				for _, want := range []string{"ID", "deployment-1", "Invoke URL", "/v1/deploy/agent-1/invoke", "evs agents deployments keys create deployment-1 --name <name>"} {
					if !strings.Contains(output, want) {
						t.Fatalf("table output missing %q:\n%s", want, output)
					}
				}
			}
		})
	}
}

func TestDeploymentUpdateSendsOnlyChangedFieldsAndPrintsOutput(t *testing.T) {
	t.Run("table", func(t *testing.T) {
		handler := &lifecycleCommandsHandler{}
		output := executeLifecycleCommand(t, handler, "agents", "deployments", "update", "deployment-1", "--status", "paused", "--rate-limit-rpm", "75")
		request := handler.updateRequest
		if request == nil || request.GetId() != "deployment-1" || request.GetStatus() != "paused" || request.GetRateLimitRpm() != 75 {
			t.Fatalf("UpdateDeployment request = %+v", request)
		}
		if request.GetMaxConcurrentSessions() != 0 || request.GetMaxTurnsPerSession() != 0 || request.GetSessionTimeoutSeconds() != 0 || request.DisableSessionTracking != nil {
			t.Fatalf("unchanged fields were sent: %+v", request)
		}
		for _, want := range []string{"ID", "deployment-1", "paused", "75"} {
			if !strings.Contains(output, want) {
				t.Fatalf("table output missing %q:\n%s", want, output)
			}
		}
	})

	t.Run("json", func(t *testing.T) {
		handler := &lifecycleCommandsHandler{}
		output := executeLifecycleCommand(t, handler, "agents", "deployments", "update", "deployment-1", "--disable-session-tracking=false", "-o", "json")
		request := handler.updateRequest
		if request == nil || request.GetId() != "deployment-1" || request.DisableSessionTracking == nil || request.GetDisableSessionTracking() {
			t.Fatalf("UpdateDeployment request = %+v", request)
		}
		if request.GetStatus() != "" || request.GetRateLimitRpm() != 0 || request.GetMaxConcurrentSessions() != 0 || request.GetMaxTurnsPerSession() != 0 || request.GetSessionTimeoutSeconds() != 0 {
			t.Fatalf("unchanged fields were sent: %+v", request)
		}
		got := decodeJSONObject(t, output)
		if got["id"] != "deployment-1" || got["disable_session_tracking"] != false {
			t.Fatalf("JSON output = %#v", got)
		}
	})
}

func TestSessionSteerRequestAndOutput(t *testing.T) {
	for _, outputFormat := range []string{"table", "json"} {
		t.Run(outputFormat, func(t *testing.T) {
			handler := &lifecycleCommandsHandler{}
			args := []string{"agents", "sessions", "steer", "session-1", "focus on the latest request"}
			if outputFormat == "json" {
				args = append(args, "-o", "json")
			}
			output := executeLifecycleCommand(t, handler, args...)
			if request := handler.steerRequest; request == nil || request.GetSessionId() != "session-1" || request.GetRole() != "user" || request.GetContent() != "focus on the latest request" {
				t.Fatalf("SteerSession request = %+v", request)
			}
			if outputFormat == "json" {
				got := decodeJSONObject(t, output)
				if got["session_id"] != "session-1" || got["accepted"] != true {
					t.Fatalf("JSON output = %#v", got)
				}
			} else {
				for _, want := range []string{"SESSION", "ACCEPTED", "MESSAGE", "session-1", "true", "steer message accepted"} {
					if !strings.Contains(output, want) {
						t.Fatalf("table output missing %q:\n%s", want, output)
					}
				}
			}
		})
	}
}

func TestSessionSteerReturnsErrorWhenRejected(t *testing.T) {
	handler := &lifecycleCommandsHandler{rejectSteer: true}
	root, _ := newLifecycleCommandsTestCommand(t, handler)
	root.SetArgs([]string{"agents", "sessions", "steer", "session-1", "focus"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "session queue is full") {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestAgentSleepResolvesNameAndPrintsOutput(t *testing.T) {
	for _, outputFormat := range []string{"table", "json"} {
		t.Run(outputFormat, func(t *testing.T) {
			handler := &lifecycleCommandsHandler{}
			args := []string{"agents", "sleep", "support-agent"}
			if outputFormat == "json" {
				args = append(args, "-o", "json")
			}
			output := executeLifecycleCommand(t, handler, args...)
			if request := handler.sleepRequest; request == nil || request.GetAgentId() != "agent-1" {
				t.Fatalf("SleepAgent request = %+v", request)
			}
			if outputFormat == "json" {
				got := decodeJSONObject(t, output)
				if got["id"] != "agent-1" || got["name"] != "support-agent" || got["sleeping"] != true {
					t.Fatalf("JSON output = %#v", got)
				}
			} else {
				for _, want := range []string{"ID", "NAME", "SLEEPING", "agent-1", "support-agent", "true"} {
					if !strings.Contains(output, want) {
						t.Fatalf("table output missing %q:\n%s", want, output)
					}
				}
			}
		})
	}
}

func TestAgentSleepReturnsErrorWhenNotSuccessful(t *testing.T) {
	handler := &lifecycleCommandsHandler{failSleep: true}
	root, _ := newLifecycleCommandsTestCommand(t, handler)
	root.SetArgs([]string{"agents", "sleep", "support-agent"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "agent stayed awake") {
		t.Fatalf("Execute() error = %v", err)
	}
}

func TestAgentWakeResolvesNameAndPrintsOutput(t *testing.T) {
	for _, outputFormat := range []string{"table", "json"} {
		t.Run(outputFormat, func(t *testing.T) {
			handler := &lifecycleCommandsHandler{}
			args := []string{"agents", "wake", "support-agent"}
			if outputFormat == "json" {
				args = append(args, "-o", "json")
			}
			output := executeLifecycleCommand(t, handler, args...)
			if request := handler.wakeRequest; request == nil || request.GetAgentId() != "agent-1" {
				t.Fatalf("WakeAgent request = %+v", request)
			}
			if outputFormat == "json" {
				got := decodeJSONObject(t, output)
				if got["id"] != "agent-1" || got["name"] != "support-agent" || got["lifecycle"] != "idle" {
					t.Fatalf("JSON output = %#v", got)
				}
			} else {
				for _, want := range []string{"ID", "NAME", "LIFECYCLE", "agent-1", "support-agent", "idle"} {
					if !strings.Contains(output, want) {
						t.Fatalf("table output missing %q:\n%s", want, output)
					}
				}
			}
		})
	}
}
