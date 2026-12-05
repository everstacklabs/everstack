package surfaceauth

// GatewayServices lists Connect services mounted by cmd/serve/start_api.go.
// Conditional mounts are included. Reverse proxies to services/ are not local handlers.
var GatewayServices = []string{
	// internal/api/grpc/*/v1 servers, registered in cmd/serve/start_api.go.
	"everstack.agents.v1.AgentsService",
	"everstack.alerts.v1.AlertsService",
	"everstack.annotations.v1.AnnotationService",
	"everstack.api_key.v1.ApiKeyService",
	"everstack.catalog.v1.CatalogService",
	"everstack.channels.v1.ChannelsService",
	"everstack.cli.v1.CLIService",
	"everstack.config.v1.ConfigService",
	"everstack.datasets.v1.DatasetService",
	"everstack.datasets.v1.EvalService",
	"everstack.datasets.v1.PlaygroundService",
	"everstack.events.v1.EventsService",
	"everstack.functions.v1.FunctionsService",
	"everstack.gateway.v1.GatewayService",
	"everstack.health.v1.HealthService",
	"everstack.hosting.v1.SitesService",
	"everstack.issues.v1.IssuesService",
	"everstack.logs.v1.LogsService",
	"everstack.mcp.v1.McpService",
	"everstack.memory.v1.MemoryService",
	"everstack.modelmetrics.v1.PublicModelMetricsService",
	"everstack.onboarding.v1.OnboardingService",
	"everstack.openai_agents.v1.OpenAIAgentsService",
	"everstack.prompts.v1.PromptService",
	"everstack.providers.v1.ModelDiscoveryService",
	"everstack.providers.v1.ProvidersService",
	"everstack.storage.v1.ObjectStorageService",
	"everstack.traces.v1.ObservabilityService",
	"everstack.traces.v1.TracesService",
	"everstack.voice.v1.VoiceService",
	"everstack.workflows.v1.WorkflowsService",
	// internal/auth/selfhosted, registered alongside auth in cmd/serve/start_api.go.
	"everstack.auth.v1.AuthService",
	"everstack.org.v1.OrganizationService",
}

// NotGatewayServices accounts for every other Connect service with a handler under internal/.
var NotGatewayServices = map[string]string{
	"everstack.backups.v1.BackupService":            "Mounted by services/cmd/serve.go behind the control-plane session interceptor, not the gateway.",
	"everstack.controlplane.v1.ControlPlaneService": "Mounted by services/cmd/serve.go (buildControlPlaneHTTPServer), not cmd/serve/start_api.go.",
	"everstack.moderation.v1.ModerationService":     "Mounted by services/cmd/serve.go (mountModerationService via moderation.Mount), not the gateway.",
}
