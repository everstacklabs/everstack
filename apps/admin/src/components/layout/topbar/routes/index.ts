import { type RouteActions } from '../types'
import { VaultApiKeysActions, VaultLlmProvidersActions } from './vault'
import { ObservabilityLogsActions, ObservabilityTracesActions, ObservabilityMetricsActions, ObservabilityReportsActions, ObservabilitySessionsActions, ObservabilityUsersActions, ObservabilityAlertsActions } from './observability'
import { LicenseStatusAndUsageActions } from './license'
import { AccountProfileActions } from './account'
import { GatewayConfigActions, GatewayMcpGatewayActions } from './gateway'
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
    }
}

