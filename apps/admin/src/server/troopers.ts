import { getApiBaseUrl } from '@/lib/api-url'

const baseUrl = getApiBaseUrl()
const restBase = `${baseUrl}/v1`

/** POST /v1/troopers/{trooperId}/sessions/stream — returns raw Response for SSE consumption */
export function createTrooperSessionStream(
    tenantId: string,
    trooperId: string,
    userInput: string,
): Promise<Response> {
    return fetch(`${restBase}/troopers/${trooperId}/sessions/stream`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ tenant_id: tenantId, user_input: userInput, enable_streaming: true }),
        credentials: 'include',
    })
}

/** POST /v1/troopers/sessions/{sessionId}/turns/stream — returns raw Response for SSE consumption */
export function steerTrooperSessionStream(
    tenantId: string,
    sessionId: string,
    userInput: string,
): Promise<Response> {
    return fetch(`${restBase}/troopers/sessions/${sessionId}/turns/stream`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ tenant_id: tenantId, user_input: userInput }),
        credentials: 'include',
    })
}
