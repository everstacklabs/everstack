package surfaceauth

import (
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/everstacklabs/everstack/internal/lib/apikey"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// Explicit registry: unlisted operations (including new RPCs) are denied for
// scoped keys. Transport POST does not imply write: RPC semantics do.
// Credential minting and API-key mutation are intentionally never grantable to
// a restricted key, so it cannot replace itself with an unrestricted key.
var procedurePermissions = map[string]string{
	"/everstack.gateway.v1.GatewayService/ListModels":                      "models.read",
	"/everstack.gateway.v1.GatewayService/ChatCompletion":                  "inference.write",
	"/everstack.gateway.v1.GatewayService/Embeddings":                      "inference.write",
	"/everstack.gateway.v1.GatewayService/Speech":                          "inference.write",
	"/everstack.gateway.v1.GatewayService/Transcription":                   "inference.write",
	"/everstack.gateway.v1.GatewayService/Translation":                     "inference.write",
	"/everstack.gateway.v1.GatewayService/ImageGeneration":                 "inference.write",
	"/everstack.gateway.v1.GatewayService/ImageEdit":                       "inference.write",
	"/everstack.gateway.v1.GatewayService/ImageVariation":                  "inference.write",
	"/everstack.gateway.v1.GatewayService/Moderation":                      "inference.write",
	"/everstack.gateway.v1.GatewayService/Rerank":                          "inference.write",
	"/everstack.gateway.v1.GatewayService/CreateResponse":                  "inference.write",
	"/everstack.gateway.v1.GatewayService/GetResponse":                     "agents.read",
	"/everstack.gateway.v1.GatewayService/CancelResponse":                  "agents.write",
	"/everstack.gateway.v1.GatewayService/DeleteResponse":                  "agents.write",
	"/everstack.gateway.v1.GatewayService/ListResponses":                   "agents.read",
	"/everstack.agents.v1.AgentsService/CreateAgent":                       "agents.write",
	"/everstack.agents.v1.AgentsService/GetAgent":                          "agents.read",
	"/everstack.agents.v1.AgentsService/ListAgents":                        "agents.read",
	"/everstack.agents.v1.AgentsService/UpdateAgent":                       "agents.write",
	"/everstack.agents.v1.AgentsService/DeleteAgent":                       "agents.write",
	"/everstack.agents.v1.AgentsService/ImportAgentFromOpencode":           "agents.write",
	"/everstack.agents.v1.AgentsService/ExportAgentToOpencode":             "agents.read",
	"/everstack.agents.v1.AgentsService/CreateSession":                     "agents.write",
	"/everstack.agents.v1.AgentsService/GetSession":                        "agents.read",
	"/everstack.agents.v1.AgentsService/ListSessions":                      "agents.read",
	"/everstack.agents.v1.AgentsService/RunTurn":                           "agents.write",
	"/everstack.agents.v1.AgentsService/CancelSession":                     "agents.write",
	"/everstack.agents.v1.AgentsService/CompleteSession":                   "agents.write",
	"/everstack.agents.v1.AgentsService/RunTurnStream":                     "agents.write",
	"/everstack.agents.v1.AgentsService/SteerSession":                      "agents.write",
	"/everstack.agents.v1.AgentsService/SubmitReview":                      "agents.write",
	"/everstack.agents.v1.AgentsService/GetReview":                         "agents.read",
	"/everstack.agents.v1.AgentsService/ListReviews":                       "agents.read",
	"/everstack.agents.v1.AgentsService/CreateSandbox":                     "sandboxes.write",
	"/everstack.agents.v1.AgentsService/GetSandboxOverview":                "sandboxes.read",
	"/everstack.agents.v1.AgentsService/ListSandboxInstances":              "sandboxes.read",
	"/everstack.agents.v1.AgentsService/GetSandboxInstance":                "sandboxes.read",
	"/everstack.agents.v1.AgentsService/DestroySandbox":                    "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ListSandboxExecutions":             "sandboxes.read",
	"/everstack.agents.v1.AgentsService/GetSandboxStats":                   "sandboxes.read",
	"/everstack.agents.v1.AgentsService/RecreateSandbox":                   "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ListSandboxTemplates":              "sandboxes.read",
	"/everstack.agents.v1.AgentsService/GetSandboxTemplate":                "sandboxes.read",
	"/everstack.agents.v1.AgentsService/GetSpawnTree":                      "agents.read",
	"/everstack.agents.v1.AgentsService/ListSpawnNodes":                    "agents.read",
	"/everstack.agents.v1.AgentsService/ListSandboxEvents":                 "sandboxes.read",
	"/everstack.agents.v1.AgentsService/ExposePort":                        "sandboxes.write",
	"/everstack.agents.v1.AgentsService/UnexposePort":                      "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ListExposedPorts":                  "sandboxes.read",
	"/everstack.agents.v1.AgentsService/DetectListeningPorts":              "sandboxes.write",
	"/everstack.agents.v1.AgentsService/CreateCron":                        "agents.write",
	"/everstack.agents.v1.AgentsService/UpdateCron":                        "agents.write",
	"/everstack.agents.v1.AgentsService/DeleteCron":                        "agents.write",
	"/everstack.agents.v1.AgentsService/ListCrons":                         "agents.read",
	"/everstack.agents.v1.AgentsService/CreateWebhook":                     "agents.write",
	"/everstack.agents.v1.AgentsService/DeleteWebhook":                     "agents.write",
	"/everstack.agents.v1.AgentsService/ListWebhooks":                      "agents.read",
	"/everstack.agents.v1.AgentsService/ListTriggers":                      "agents.read",
	"/everstack.agents.v1.AgentsService/SetupMemory":                       "agents.write",
	"/everstack.agents.v1.AgentsService/ListGitHubInstallations":           "agents.read",
	"/everstack.agents.v1.AgentsService/RemoveGitHubInstallation":          "agents.write",
	"/everstack.agents.v1.AgentsService/LinkGitHubInstallation":            "agents.write",
	"/everstack.agents.v1.AgentsService/ListGitHubRepositories":            "agents.read",
	"/everstack.agents.v1.AgentsService/ListGitHubBranches":                "agents.read",
	"/everstack.agents.v1.AgentsService/StopSandbox":                       "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ReviveSandbox":                     "sandboxes.write",
	"/everstack.agents.v1.AgentsService/TerminateSandbox":                  "sandboxes.write",
	"/everstack.agents.v1.AgentsService/UpdateSandboxAutoIntervals":        "sandboxes.write",
	"/everstack.agents.v1.AgentsService/AddSSHKey":                         "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ListSSHKeys":                       "sandboxes.read",
	"/everstack.agents.v1.AgentsService/DeleteSSHKey":                      "sandboxes.write",
	"/everstack.agents.v1.AgentsService/GrantSandboxSSHAccess":             "sandboxes.write",
	"/everstack.agents.v1.AgentsService/RevokeSandboxSSHAccess":            "sandboxes.write",
	"/everstack.agents.v1.AgentsService/GetSandboxSSHInfo":                 "sandboxes.read",
	"/everstack.agents.v1.AgentsService/ListSandboxSSHTokens":              "sandboxes.read",
	"/everstack.agents.v1.AgentsService/GetSandboxPreviewUrl":              "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ResizeSandbox":                     "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ContentSearch":                     "sandboxes.write",
	"/everstack.agents.v1.AgentsService/GlobalReplace":                     "sandboxes.write",
	"/everstack.agents.v1.AgentsService/SandboxLSP":                        "sandboxes.write",
	"/everstack.agents.v1.AgentsService/SandboxLSPInfo":                    "sandboxes.write",
	"/everstack.agents.v1.AgentsService/SandboxMetricsHistory":             "sandboxes.write",
	"/everstack.agents.v1.AgentsService/SandboxMetricsBatch":               "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ComputerUse":                       "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ComputerUseInfo":                   "sandboxes.write",
	"/everstack.agents.v1.AgentsService/ListAgentMemories":                 "agents.read",
	"/everstack.agents.v1.AgentsService/CreateAgentMemory":                 "agents.write",
	"/everstack.agents.v1.AgentsService/UpdateAgentMemory":                 "agents.write",
	"/everstack.agents.v1.AgentsService/DeactivateAgentMemory":             "agents.write",
	"/everstack.agents.v1.AgentsService/DeleteAgentMemory":                 "agents.write",
	"/everstack.agents.v1.AgentsService/DeployAgent":                       "agents.write",
	"/everstack.agents.v1.AgentsService/ListDeployments":                   "agents.read",
	"/everstack.agents.v1.AgentsService/GetDeployment":                     "agents.read",
	"/everstack.agents.v1.AgentsService/UpdateDeployment":                  "agents.write",
	"/everstack.agents.v1.AgentsService/CreateDeploymentKey":               "agents.write",
	"/everstack.agents.v1.AgentsService/ListDeploymentKeys":                "agents.read",
	"/everstack.agents.v1.AgentsService/RevokeDeploymentKey":               "agents.write",
	"/everstack.agents.v1.AgentsService/ListDeploymentInvocations":         "agents.read",
	"/everstack.agents.v1.AgentsService/CreateAgentTrigger":                "agents.write",
	"/everstack.agents.v1.AgentsService/ListAgentTriggers":                 "agents.read",
	"/everstack.agents.v1.AgentsService/ListWorkflowTriggers":              "agents.read",
	"/everstack.agents.v1.AgentsService/GetAgentTrigger":                   "agents.read",
	"/everstack.agents.v1.AgentsService/UpdateAgentTrigger":                "agents.write",
	"/everstack.agents.v1.AgentsService/DeleteAgentTrigger":                "agents.write",
	"/everstack.agents.v1.AgentsService/TestAgentTrigger":                  "agents.write",
	"/everstack.agents.v1.AgentsService/ListAgentTriggerExecutions":        "agents.read",
	"/everstack.agents.v1.AgentsService/ProvisionAgent":                    "agents.write",
	"/everstack.agents.v1.AgentsService/SleepAgent":                        "agents.write",
	"/everstack.agents.v1.AgentsService/WakeAgent":                         "agents.write",
	"/everstack.agents.v1.AgentsService/CreateAgentLink":                   "agents.write",
	"/everstack.agents.v1.AgentsService/ListAgentLinks":                    "agents.read",
	"/everstack.agents.v1.AgentsService/DeleteAgentLink":                   "agents.write",
	"/everstack.agents.v1.AgentsService/BindAgentChannel":                  "agents.write",
	"/everstack.agents.v1.AgentsService/UnbindAgentChannel":                "agents.write",
	"/everstack.agents.v1.AgentsService/ListAgentChannelBindings":          "agents.read",
	"/everstack.agents.v1.AgentsService/CreateTrooper":                     "agents.write",
	"/everstack.agents.v1.AgentsService/GetTrooper":                        "agents.read",
	"/everstack.agents.v1.AgentsService/ListTroopers":                      "agents.read",
	"/everstack.agents.v1.AgentsService/UpdateTrooper":                     "agents.write",
	"/everstack.agents.v1.AgentsService/DeleteTrooper":                     "agents.write",
	"/everstack.agents.v1.AgentsService/ProvisionTrooper":                  "agents.write",
	"/everstack.agents.v1.AgentsService/SleepTrooper":                      "agents.write",
	"/everstack.agents.v1.AgentsService/WakeTrooper":                       "agents.write",
	"/everstack.agents.v1.AgentsService/CreateTrooperLink":                 "agents.write",
	"/everstack.agents.v1.AgentsService/ListTrooperLinks":                  "agents.read",
	"/everstack.agents.v1.AgentsService/DeleteTrooperLink":                 "agents.write",
	"/everstack.agents.v1.AgentsService/BindChannelToTrooper":              "agents.write",
	"/everstack.agents.v1.AgentsService/UnbindChannelFromTrooper":          "agents.write",
	"/everstack.agents.v1.AgentsService/ListTrooperChannelBindings":        "agents.read",
	"/everstack.agents.v1.AgentsService/ListSandboxVolumes":                "sandboxes.read",
	"/everstack.agents.v1.AgentsService/CreateSandboxVolume":               "sandboxes.write",
	"/everstack.agents.v1.AgentsService/DeleteSandboxVolume":               "sandboxes.write",
	"/everstack.agents.v1.AgentsService/CreateAgentRevision":               "agents.write",
	"/everstack.agents.v1.AgentsService/GetActiveAgentRevision":            "agents.read",
	"/everstack.agents.v1.AgentsService/GetAgentRevision":                  "agents.read",
	"/everstack.memory.v1.MemoryService/CreateCollection":                  "memory.write",
	"/everstack.memory.v1.MemoryService/GetCollection":                     "memory.read",
	"/everstack.memory.v1.MemoryService/ListCollections":                   "memory.read",
	"/everstack.memory.v1.MemoryService/DeleteCollection":                  "memory.write",
	"/everstack.memory.v1.MemoryService/AddDocuments":                      "memory.write",
	"/everstack.memory.v1.MemoryService/DeleteDocument":                    "memory.write",
	"/everstack.memory.v1.MemoryService/QueryCollection":                   "memory.write",
	"/everstack.memory.v1.MemoryService/GetMemoryAnalytics":                "memory.read",
	"/everstack.functions.v1.FunctionsService/CreateFunction":              "functions.write",
	"/everstack.functions.v1.FunctionsService/GetFunction":                 "functions.read",
	"/everstack.functions.v1.FunctionsService/InvokeFunction":              "functions.write",
	"/everstack.functions.v1.FunctionsService/ListFunctionExecutions":      "functions.read",
	"/everstack.functions.v1.FunctionsService/GetFunctionExecution":        "functions.read",
	"/everstack.functions.v1.FunctionsService/GetFunctionByName":           "functions.read",
	"/everstack.functions.v1.FunctionsService/ListFunctions":               "functions.read",
	"/everstack.functions.v1.FunctionsService/UpdateFunction":              "functions.write",
	"/everstack.functions.v1.FunctionsService/DeleteFunction":              "functions.write",
	"/everstack.functions.v1.FunctionsService/GetIsolationStatus":          "functions.read",
	"/everstack.workflows.v1.WorkflowsService/CreateWorkflow":              "workflows.write",
	"/everstack.workflows.v1.WorkflowsService/GetWorkflow":                 "workflows.read",
	"/everstack.workflows.v1.WorkflowsService/ListWorkflows":               "workflows.read",
	"/everstack.workflows.v1.WorkflowsService/UpdateWorkflow":              "workflows.write",
	"/everstack.workflows.v1.WorkflowsService/DeleteWorkflow":              "workflows.write",
	"/everstack.workflows.v1.WorkflowsService/ExecuteWorkflow":             "workflows.write",
	"/everstack.workflows.v1.WorkflowsService/GetWorkflowVersionHistory":   "workflows.read",
	"/everstack.workflows.v1.WorkflowsService/GetWorkflowAtVersion":        "workflows.read",
	"/everstack.workflows.v1.WorkflowsService/SaveWorkflowDraft":           "workflows.write",
	"/everstack.workflows.v1.WorkflowsService/PublishWorkflow":             "workflows.write",
	"/everstack.workflows.v1.WorkflowsService/UnpublishWorkflow":           "workflows.write",
	"/everstack.workflows.v1.WorkflowsService/ListWorkflowExecutions":      "workflows.read",
	"/everstack.workflows.v1.WorkflowsService/GetWorkflowExecution":        "workflows.read",
	"/everstack.workflows.v1.WorkflowsService/ReplayWorkflowExecution":     "workflows.write",
	"/everstack.storage.v1.ObjectStorageService/ConfigureStorage":          "storage.write",
	"/everstack.storage.v1.ObjectStorageService/GetStorageConfig":          "storage.read",
	"/everstack.storage.v1.ObjectStorageService/ListStorageConfigs":        "storage.read",
	"/everstack.storage.v1.ObjectStorageService/UpdateStorageConfig":       "storage.write",
	"/everstack.storage.v1.ObjectStorageService/DeleteStorageConfig":       "storage.write",
	"/everstack.storage.v1.ObjectStorageService/GetPresignedUploadURL":     "storage.write",
	"/everstack.storage.v1.ObjectStorageService/CompleteUpload":            "storage.write",
	"/everstack.storage.v1.ObjectStorageService/GetUploadStatus":           "storage.read",
	"/everstack.storage.v1.ObjectStorageService/GetPresignedDownloadURL":   "storage.read",
	"/everstack.storage.v1.ObjectStorageService/DeleteObject":              "storage.write",
	"/everstack.storage.v1.ObjectStorageService/ListObjects":               "storage.read",
	"/everstack.storage.v1.ObjectStorageService/GetStorageUsage":           "storage.read",
	"/everstack.traces.v1.ObservabilityService/GetMetricsDashboard":        "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetMetricsTimeSeries":       "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetMetricsBreakdown":        "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetMetricsTable":            "observability.read",
	"/everstack.traces.v1.ObservabilityService/ListTraceSessions":          "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetTraceSession":            "observability.read",
	"/everstack.traces.v1.ObservabilityService/ListTraceUsers":             "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetTraceUser":               "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetOutcomeDashboard":        "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetOutcomeTimeSeries":       "observability.read",
	"/everstack.traces.v1.ObservabilityService/ListCustomDashboards":       "observability.read",
	"/everstack.traces.v1.ObservabilityService/GetCustomDashboard":         "observability.read",
	"/everstack.traces.v1.ObservabilityService/CreateCustomDashboard":      "observability.write",
	"/everstack.traces.v1.ObservabilityService/UpdateCustomDashboard":      "observability.write",
	"/everstack.traces.v1.ObservabilityService/DeleteCustomDashboard":      "observability.write",
	"/everstack.traces.v1.TracesService/ListTraces":                        "observability.read",
	"/everstack.traces.v1.TracesService/GetTraceByID":                      "observability.read",
	"/everstack.traces.v1.TracesService/GetTrace":                          "observability.read",
	"/everstack.traces.v1.TracesService/GetTraceTree":                      "observability.read",
	"/everstack.traces.v1.TracesService/GetTraceLogs":                      "observability.read",
	"/everstack.traces.v1.TracesService/GetRichTrace":                      "observability.read",
	"/everstack.traces.v1.TracesService/ListRichTraces":                    "observability.read",
	"/everstack.traces.v1.TracesService/StreamEnhancedObservations":        "observability.read",
	"/everstack.traces.v1.TracesService/GetWorkflowMetrics":                "observability.read",
	"/everstack.traces.v1.TracesService/ListObservationsByStep":            "observability.read",
	"/everstack.traces.v1.TracesService/GetObservationIO":                  "observability.read",
	"/everstack.traces.v1.TracesService/GetTraceAnalytics":                 "observability.read",
	"/everstack.traces.v1.TracesService/GetPerformanceBreakdown":           "observability.read",
	"/everstack.traces.v1.TracesService/GetResourceUtilization":            "observability.read",
	"/everstack.traces.v1.TracesService/GetTraceScores":                    "observability.read",
	"/everstack.traces.v1.TracesService/CreateScore":                       "observability.write",
	"/everstack.traces.v1.TracesService/DeleteScore":                       "observability.write",
	"/everstack.traces.v1.TracesService/GetTraceOverlay":                   "observability.read",
	"/everstack.traces.v1.TracesService/UpdateTraceOverlay":                "observability.write",
	"/everstack.traces.v1.TracesService/CreateCustomObservation":           "observability.write",
	"/everstack.traces.v1.TracesService/BatchCreateCustomObservations":     "observability.write",
	"/everstack.traces.v1.TracesService/ListCustomObservations":            "observability.read",
	"/everstack.traces.v1.TracesService/CreateTraceAnnotation":             "observability.write",
	"/everstack.traces.v1.TracesService/ListTraceAnnotations":              "observability.read",
	"/everstack.traces.v1.TracesService/ListCustomColumns":                 "observability.read",
	"/everstack.traces.v1.TracesService/UpsertCustomColumn":                "observability.write",
	"/everstack.traces.v1.TracesService/DeleteCustomColumn":                "observability.write",
	"/everstack.traces.v1.TracesService/ListTraceViews":                    "observability.read",
	"/everstack.traces.v1.TracesService/UpsertTraceView":                   "observability.write",
	"/everstack.traces.v1.TracesService/DeleteTraceView":                   "observability.write",
	"/everstack.traces.v1.TracesService/ListSemanticMappings":              "observability.read",
	"/everstack.traces.v1.TracesService/AddSemanticMapping":                "observability.write",
	"/everstack.traces.v1.TracesService/DeleteSemanticMapping":             "observability.write",
	"/everstack.traces.v1.TracesService/ListClassificationRules":           "observability.read",
	"/everstack.traces.v1.TracesService/AddClassificationRule":             "observability.write",
	"/everstack.traces.v1.TracesService/DeleteClassificationRule":          "observability.write",
	"/everstack.logs.v1.LogsService/ListLogs":                              "observability.read",
	"/everstack.logs.v1.LogsService/ListLogCustomColumns":                  "observability.read",
	"/everstack.logs.v1.LogsService/UpsertLogCustomColumn":                 "observability.write",
	"/everstack.logs.v1.LogsService/DeleteLogCustomColumn":                 "observability.write",
	"/everstack.providers.v1.ModelDiscoveryService/SearchModels":           "providers.read",
	"/everstack.providers.v1.ModelDiscoveryService/AddCustomModel":         "providers.write",
	"/everstack.providers.v1.ModelDiscoveryService/ListCustomModels":       "providers.read",
	"/everstack.providers.v1.ModelDiscoveryService/DeleteCustomModel":      "providers.write",
	"/everstack.providers.v1.ModelDiscoveryService/UpdateCustomModel":      "providers.write",
	"/everstack.providers.v1.ModelDiscoveryService/GetCustomModel":         "providers.read",
	"/everstack.providers.v1.ProvidersService/ListProviderCatalog":         "providers.read",
	"/everstack.providers.v1.ProvidersService/ListConfiguredProviders":     "providers.read",
	"/everstack.providers.v1.ProvidersService/GetProvider":                 "providers.read",
	"/everstack.providers.v1.ProvidersService/ConfigureProvider":           "providers.write",
	"/everstack.providers.v1.ProvidersService/ToggleProvider":              "providers.write",
	"/everstack.providers.v1.ProvidersService/DeleteProviderConfiguration": "providers.write",
	"/everstack.providers.v1.ProvidersService/UpdateAPIKeyWeight":          "providers.write",
	"/everstack.providers.v1.ProvidersService/ListProviderAPIKeys":         "providers.read",
	"/everstack.providers.v1.ProvidersService/GetSyncStatus":               "providers.read",
	"/everstack.api_key.v1.ApiKeyService/ListApiKeys":                      "api_keys.read",
	"/everstack.mcp.v1.McpService/RegisterMcpServer":                       "mcp.write",
	"/everstack.mcp.v1.McpService/GetMcpServer":                            "mcp.read",
	"/everstack.mcp.v1.McpService/ListMcpServers":                          "mcp.read",
	"/everstack.mcp.v1.McpService/UpdateMcpServer":                         "mcp.write",
	"/everstack.mcp.v1.McpService/DeleteMcpServer":                         "mcp.write",
	"/everstack.mcp.v1.McpService/DiscoverTools":                           "mcp.write",
	"/everstack.mcp.v1.McpService/ListFederatedTools":                      "mcp.read",
	"/everstack.mcp.v1.McpService/CallTool":                                "mcp.write",
	"/everstack.mcp.v1.McpService/GetMcpServerHealth":                      "mcp.read",
}

func permissionProcedure(capabilities []string, procedure string) bool {
	scope, ok := procedurePermissions[procedure]
	return ok && apikey.Permits(capabilities, scope)
}

type permissionRoute struct {
	method string
	path   *regexp.Regexp
	scope  string
}

var permissionRoutes []permissionRoute
var permissionRoutesOnce sync.Once

// Reuse the protobuf's actual HTTP bindings, never HTTP verb/name guessing.
// Only bindings of an explicitly classified procedure are eligible.
func loadPermissionRoutes() {
	var add func(*annotations.HttpRule, string)
	add = func(rule *annotations.HttpRule, scope string) {
		if rule == nil {
			return
		}
		method, path := "", ""
		switch p := rule.Pattern.(type) {
		case *annotations.HttpRule_Get:
			method, path = http.MethodGet, p.Get
		case *annotations.HttpRule_Post:
			method, path = http.MethodPost, p.Post
		case *annotations.HttpRule_Put:
			method, path = http.MethodPut, p.Put
		case *annotations.HttpRule_Patch:
			method, path = http.MethodPatch, p.Patch
		case *annotations.HttpRule_Delete:
			method, path = http.MethodDelete, p.Delete
		}
		if path != "" {
			// Complex wildcard bindings require an explicit classification.
			if !strings.Contains(path, "=") {
				parts := regexp.MustCompile(`\{[^}]+\}`).Split(path, -1)
				pattern := "^"
				for i, part := range parts {
					if i > 0 {
						pattern += `[^/]+`
					}
					pattern += regexp.QuoteMeta(part)
				}
				permissionRoutes = append(permissionRoutes, permissionRoute{method, regexp.MustCompile(pattern + "$"), scope})
			}
		}
		for _, binding := range rule.AdditionalBindings {
			add(binding, scope)
		}
	}
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		services := file.Services()
		for i := 0; i < services.Len(); i++ {
			svc := services.Get(i)
			for j := 0; j < svc.Methods().Len(); j++ {
				method := svc.Methods().Get(j)
				scope, ok := procedurePermissions["/"+string(svc.FullName())+"/"+string(method.Name())]
				if !ok || !proto.HasExtension(method.Options(), annotations.E_Http) {
					continue
				}
				if rule, ok := proto.GetExtension(method.Options(), annotations.E_Http).(*annotations.HttpRule); ok {
					add(rule, scope)
				}
			}
		}
		return true
	})
}

func permissionHTTP(capabilities []string, method, path string) bool {
	// Connect and gRPC URLs pass through HTTP auth on some installations.
	if scope, ok := procedurePermissions[path]; ok {
		return method == http.MethodPost && apikey.Permits(capabilities, scope)
	}
	path = strings.TrimPrefix(path, "/openai")
	switch method + " " + path {
	case "POST /v1/chat/completions", "POST /v1/responses", "POST /v1/embeddings", "POST /v1/messages":
		return apikey.Permits(capabilities, "inference.write")
	case "GET /v1/models", "GET /v1/gateway/models":
		return apikey.Permits(capabilities, "models.read")
	}
	permissionRoutesOnce.Do(loadPermissionRoutes)
	// Overlapping HTTP templates can classify an operation differently. Deny
	// unless every matching classification is permitted; the RPC hop checks
	// the selected procedure again as defense in depth.
	matched := false
	for _, route := range permissionRoutes {
		if route.method == method && route.path.MatchString(path) {
			matched = true
			if !apikey.Permits(capabilities, route.scope) {
				return false
			}
		}
	}
	return matched
}
