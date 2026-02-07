import { type RouteActions } from '../types'
import { VaultApiKeysActions, VaultLlmProvidersActions } from './vault'
import { ObservabilityLogsActions, ObservabilityTracesActions, ObservabilityMetricsActions, ObservabilityReportsActions, ObservabilitySessionsActions, ObservabilityUsersActions, ObservabilityAlertsActions } from './observability'
import { LicenseStatusAndUsageActions } from './license'
import { AccountProfileActions } from './account'
import { GatewayConfigActions, GatewayMcpGatewayActions } from './gateway'
import { DeploymentsFunctionsActions, DeploymentsStudioActions, DeploymentsStudioNewActions, DeploymentsSandboxesActions, DeploymentsAgentsActions, DeploymentsAgentsDetailActions, DeploymentsAgentsSessionDetailActions } from './deployments'
export const routeActions: RouteActions = {
    '/vault': {
        "/api-keys": VaultApiKeysActions,
        "/llm-providers": VaultLlmProvidersActions,
    },
    '/observability': {
        "/logs": ObservabilityLogsActions,
        "/traces": ObservabilityTracesActions,
        "/metrics": ObservabilityMetricsActions,
        "/reports": ObservabilityReportsActions,
        "/alerts": ObservabilityAlertsActions,
        "/sessions": ObservabilitySessionsActions,
        "/users": ObservabilityUsersActions,
    },
    '/settings': {
        "/events": SettingsEventsActions,
    },
    '/license': {
    },
    '/account': {
        "/profile": AccountProfileActions,
    },
    '/gateway': {
        "/config": GatewayConfigActions,
        "/mcp-gateway": GatewayMcpGatewayActions,
    },
    '/deployments': {
        "/functions": DeploymentsFunctionsActions,
        "/agents": DeploymentsAgentsActions,
        "/agents/*": DeploymentsAgentsDetailActions,
        "/agents/sessions/*": DeploymentsAgentsSessionDetailActions,
        "/studio": DeploymentsStudioActions,
        "/studio/new": DeploymentsStudioNewActions,
        "/sandboxes": DeploymentsSandboxesActions,
    }
}

