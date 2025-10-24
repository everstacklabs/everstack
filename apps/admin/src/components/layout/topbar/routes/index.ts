import { type RouteActions } from '../types'
import { vaultApiKeysActions } from './vault'
import { observabilityEventsActions, observabilityLogsActions } from './observability'
import { vaultLlmProvidersActions } from './vault/llm-providers'
import { observabilityTracesActions } from './observability/traces'

export const routeActions: RouteActions = {
    '/vault': {
        "/api-keys": vaultApiKeysActions,
        "/llm-providers": vaultLlmProvidersActions,
    },
    '/observability': {
        "/logs": observabilityLogsActions,
        "/traces": observabilityTracesActions,
        "/events": observabilityEventsActions,
    }
}

