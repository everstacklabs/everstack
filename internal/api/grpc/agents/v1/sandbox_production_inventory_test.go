package v1

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// V checks managed mounts and deletes in the service (TestProductionVolumeTransports).
// P requires production access. D also requires delete. A dash means
// read only, fresh allocation or no machine operation. Compare the entire
// service, including methods whose request has no sandbox_id.
const machineRPCInventory = `- CreateAgent POST /v1/agents
- GetAgent GET /v1/agents/{id}
- ListAgents GET /v1/agents
D UpdateAgent PATCH /v1/agents/{id}
D DeleteAgent DELETE /v1/agents/{id}
- ImportAgentFromOpencode POST /v1/agents/import/opencode
- ExportAgentToOpencode GET /v1/agents/{id}/export/opencode
- CreateSession POST /v1/agents/sessions
- GetSession GET /v1/agents/sessions/{id}
- ListSessions GET /v1/agents/sessions
- RunTurn POST /v1/agents/sessions/{session_id}/turns
D CancelSession POST /v1/agents/sessions/{session_id}/cancel
D CompleteSession POST /v1/agents/sessions/{session_id}/complete
- RunTurnStream POST /v1/agents/sessions/{session_id}/turns/stream
- SteerSession POST /v1/agents/sessions/{session_id}/steer
- SubmitReview POST /v1/agents/reviews/{review_id}/submit
- GetReview GET /v1/agents/reviews/{review_id}
- ListReviews GET /v1/agents/reviews
P ForkSandbox POST /v1/sandbox/{sandbox_id}/fork
P CaptureSandboxCheckpoint POST /v1/sandbox/{sandbox_id}/checkpoints
- GetSandboxRecoveryOperation GET /v1/sandbox-recovery/operations/{operation_id}
- ListSandboxCheckpoints GET /v1/sandbox-recovery/checkpoints
D DeleteSandboxCheckpoint DELETE /v1/sandbox-recovery/checkpoints/{checkpoint_id}
P RestoreSandboxCheckpoint POST /v1/sandbox-recovery/checkpoints/{checkpoint_id}/restore
- GetSandboxBackupSettings GET /v1/sandbox/{sandbox_id}/backup-settings
P UpdateSandboxBackupPolicy PUT /v1/sandbox/{sandbox_id}/backup-policy
- EstimateSandboxRecoveryCost GET /v1/sandbox-recovery/estimate
V CreateSandbox POST /v1/sandbox
- GetSandboxOverview GET /v1/sandbox/overview
- ListSandboxUsage GET /v1/sandbox/usage
- ListSandboxProjects GET /v1/sandbox/projects
- SaveSandboxProject POST /v1/sandbox/projects
- GetSandboxProject GET /v1/sandbox/projects/{project_id}
- DeleteSandboxProject DELETE /v1/sandbox/projects/{project_id}
- ListSandboxCodingTasks GET /v1/sandbox/projects/{project_id}/tasks
P StartSandboxCodingTask POST /v1/sandbox/projects/{project_id}/tasks
- GetSandboxCodingTask GET /v1/sandbox/projects/{project_id}/tasks/{task_id}
P ControlSandboxCodingTask POST /v1/sandbox/projects/{project_id}/tasks/{task_id}/control
- ListSandboxInstances GET /v1/sandbox/instances
- GetSandboxInstance GET /v1/sandbox/instances/{sandbox_id}
D DestroySandbox DELETE /v1/sandbox/{session_id}
- ListSandboxExecutions GET /v1/sandbox/{sandbox_id}/executions
- GetSandboxStats GET /v1/sandbox/{session_id}/stats
D RecreateSandbox POST /v1/sandbox/recreate
- ListSandboxMachines GET /v1/sandbox/catalog/machines
- ListSandboxTemplates GET /v1/sandbox/templates
- GetSandboxTemplate GET /v1/sandbox/templates/{template_id}
- GetSpawnTree GET /v1/agents/spawn-trees/{tree_id}
- ListSpawnNodes GET /v1/agents/sessions/{session_id}/spawn-nodes
- ListSandboxEvents GET /v1/sandbox/{sandbox_id}/events
P ExposePort POST /v1/sandbox/{session_id}/ports
P UnexposePort DELETE /v1/sandbox/{session_id}/ports/{port}
- ListExposedPorts GET /v1/sandbox/{session_id}/ports
- DetectListeningPorts GET /v1/sandbox/{session_id}/ports/detect
P CreateCron POST /v1/sandbox/crons
P UpdateCron PATCH /v1/sandbox/crons/{id}
D DeleteCron DELETE /v1/sandbox/crons/{id}
- ListCrons GET /v1/sandbox/crons
P CreateWebhook POST /v1/sandbox/webhooks
D DeleteWebhook DELETE /v1/sandbox/webhooks/{id}
- ListWebhooks GET /v1/sandbox/webhooks
- ListTriggers GET /v1/sandbox/triggers
- SetupMemory POST /v1/agents/memory/setup
- ListGitHubInstallations GET /v1/integrations/github/installations
- RemoveGitHubInstallation DELETE /v1/integrations/github/installations/{installation_id}
- LinkGitHubInstallation POST /v1/integrations/github/installations/link
- ListGitHubRepositories GET /v1/integrations/github/installations/{installation_id}/repos
- ListGitHubBranches GET /v1/integrations/github/installations/{installation_id}/repos/{owner}/{repo}/branches
P StopSandbox POST /v1/sandbox/{sandbox_id}/stop
P ReviveSandbox POST /v1/sandbox/{sandbox_id}/revive
D TerminateSandbox POST /v1/sandbox/{sandbox_id}/terminate
P UpdateSandboxAutoIntervals POST /v1/sandbox/instances/{sandbox_id}/auto-intervals
- AddSSHKey POST /v1/settings/ssh-keys
- ListSSHKeys GET /v1/settings/ssh-keys
D DeleteSSHKey DELETE /v1/settings/ssh-keys/{key_id}
P GrantSandboxSSHAccess POST /v1/sandbox/{sandbox_id}/ssh/access
D RevokeSandboxSSHAccess DELETE /v1/sandbox/{sandbox_id}/ssh/access/{user_id}
- GetSandboxSSHInfo GET /v1/sandbox/{sandbox_id}/ssh/info
P CreateSandboxSSHToken POST /v1/sandbox/{sandbox_id}/ssh-tokens
- ListSandboxSSHTokens GET /v1/sandbox/{sandbox_id}/ssh-tokens
D RevokeSandboxSSHToken DELETE /v1/sandbox/{sandbox_id}/ssh-tokens/{token_id}
- GetSandboxPreviewUrl POST /v1/sandbox/instances/{sandbox_id}/preview-url
P UpdateSandboxAccess POST /v1/sandbox/instances/{sandbox_id}/access
P ResizeSandbox POST /v1/sandbox/instances/{sandbox_id}/resize
P ContentSearch POST /v1/sandbox/instances/{sandbox_id}/files/content-search
P GlobalReplace POST /v1/sandbox/instances/{sandbox_id}/files/global-replace
P SandboxLSP POST /v1/sandbox/instances/{sandbox_id}/lsp/{lang}/{op}
- SandboxLSPInfo GET /v1/sandbox/instances/{sandbox_id}/lsp
- SandboxMetricsHistory GET /v1/sandbox/instances/{sandbox_id}/metrics/history
- SandboxMetricsBatch GET /v1/sandbox/metrics/batch
P ComputerUse POST /v1/sandbox/instances/{sandbox_id}/computer/{op=**}
- ComputerUseInfo GET /v1/sandbox/instances/{sandbox_id}/computer
- ListAgentMemories GET /v1/agents/{agent_id}/memories
- CreateAgentMemory POST /v1/agents/{agent_id}/memories
- UpdateAgentMemory PATCH /v1/agents/memories/{memory_id}
- DeactivateAgentMemory POST /v1/agents/memories/{memory_id}/deactivate
- DeleteAgentMemory DELETE /v1/agents/memories/{memory_id}
- DeployAgent POST /v1/agents/{agent_id}/deploy
- ListDeployments GET /v1/agents/{agent_id}/deployments
- GetDeployment GET /v1/deployments/{id}
- UpdateDeployment PATCH /v1/deployments/{id}
- CreateDeploymentKey POST /v1/deployments/{deployment_id}/keys
- ListDeploymentKeys GET /v1/deployments/{deployment_id}/keys
- RevokeDeploymentKey DELETE /v1/deployments/keys/{key_id}
- ListDeploymentInvocations GET /v1/deployments/{deployment_id}/invocations
- CreateAgentTrigger POST /v1/agents/{agent_id}/triggers
- ListAgentTriggers GET /v1/agents/{agent_id}/triggers
- ListWorkflowTriggers GET /v1/workflows/{workflow_id}/triggers
- GetAgentTrigger GET /v1/agent-triggers/{id}
- UpdateAgentTrigger PATCH /v1/agent-triggers/{id}
- DeleteAgentTrigger DELETE /v1/agent-triggers/{id}
- TestAgentTrigger POST /v1/agent-triggers/{id}/test
- ListAgentTriggerExecutions GET /v1/agent-triggers/{trigger_id}/executions
P ProvisionAgent POST /v1/agents/{agent_id}/provision
P SleepAgent POST /v1/agents/{agent_id}/sleep
P WakeAgent POST /v1/agents/{agent_id}/wake
- CreateAgentLink POST /v1/agents/{source_agent_id}/links
- ListAgentLinks GET /v1/agents/{agent_id}/links
- DeleteAgentLink DELETE /v1/agent-links/{link_id}
- BindAgentChannel POST /v1/agents/{agent_id}/channels
- UnbindAgentChannel DELETE /v1/agents/{agent_id}/channels/{channel_config_id}
- ListAgentChannelBindings GET /v1/agents/{agent_id}/channels
- CreateTrooper POST /v1/troopers
- GetTrooper GET /v1/troopers/{id}
- ListTroopers GET /v1/troopers
- UpdateTrooper PATCH /v1/troopers/{id}
D DeleteTrooper DELETE /v1/troopers/{id}
P ProvisionTrooper POST /v1/troopers/{trooper_id}/provision
P SleepTrooper POST /v1/troopers/{trooper_id}/sleep
P WakeTrooper POST /v1/troopers/{trooper_id}/wake
- CreateTrooperLink POST /v1/troopers/{source_trooper_id}/links
- ListTrooperLinks GET /v1/troopers/{trooper_id}/links
- DeleteTrooperLink DELETE /v1/trooper-links/{link_id}
- BindChannelToTrooper POST /v1/troopers/{trooper_id}/channels
- UnbindChannelFromTrooper DELETE /v1/troopers/{trooper_id}/channels/{channel_config_id}
- ListTrooperChannelBindings GET /v1/troopers/{trooper_id}/channels
- ListSandboxVolumes GET /v1/volumes
- CreateSandboxVolume POST /v1/volumes
V DeleteSandboxVolume DELETE /v1/volumes/{volume_id}
- CreateAgentRevision POST /v1/agents/{agent_id}/revisions
- GetActiveAgentRevision GET /v1/agents/{agent_id}/revisions/active
- GetAgentRevision GET /v1/agent-revisions/{revision_id}`

type machineMethod struct {
	name, method, path string
	input              protoreflect.MessageType
	action             machineAction
}

func machineMethods(t *testing.T) []machineMethod {
	t.Helper()
	methods := CreateServer().FileDescriptor().Services().ByName("AgentsService").Methods()
	var inventory []string
	var result []machineMethod
	for i := 0; i < methods.Len(); i++ {
		m := methods.Get(i)
		input, err := protoregistry.GlobalTypes.FindMessageByName(m.Input().FullName())
		require.NoError(t, err)
		action := machineRPC(input.New().Interface())
		rule := proto.GetExtension(m.Options(), annotations.E_Http).(*annotations.HttpRule)
		require.NotNil(t, rule, m.Name())
		require.Empty(t, rule.AdditionalBindings, m.Name())
		field := rule.ProtoReflect().WhichOneof(rule.ProtoReflect().Descriptor().Oneofs().ByName("pattern"))
		method, path := strings.ToUpper(string(field.Name())), rule.ProtoReflect().Get(field).String()
		inventory = append(inventory, fmt.Sprintf("%s %s %s %s", []string{"-", "P", "D", "R", "V"}[action], m.Name(), method, path))
		if action != noMachineWrite && action != volumeWrite {
			result = append(result, machineMethod{string(m.Name()), method, path, input, action})
		}
	}
	require.Equal(t, machineRPCInventory, strings.Join(inventory, "\n"))
	return result
}

func TestMachineRPCInventory(t *testing.T) {
	machineMethods(t)
}
