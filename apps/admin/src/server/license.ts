import { createServerTransport } from '@/server'
import { getApiBaseUrl } from '@/lib/api-url'

const env = (
    (typeof import.meta !== 'undefined'
        ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
        : undefined) ?? {}
) as Record<string, string | undefined>

const baseUrl = getApiBaseUrl()
const connectBase = (env.VITE_CONNECT_BASE_PATH as string | undefined) ?? ''

const transport = createServerTransport(undefined, {
    baseUrl: `${baseUrl}${connectBase}`,
    interceptors: [],
})

const gatewayClient = createClientFor(GatewayService)(transport)



/**
 * Get the current gateway instance status
 */
export async function getGatewayStatus(): Promise<GetGatewayInstanceStatusResponse> {
    const req: GetGatewayInstanceStatusRequest = create(GetGatewayInstanceStatusRequestSchema, {})
    return gatewayClient.getGatewayInstanceStatus(req)
}

/**
 * Get the current trial mode status
 */
export async function getTrialStatus(): Promise<GetTrialStatusResponse> {
    const req: GetTrialStatusRequest = create(GetTrialStatusRequestSchema, {})
    return gatewayClient.getTrialStatus(req)
}

/**
 * Get detailed license monitor status including usage and feature gates
 */
export async function getLicenseStatus(): Promise<GetLicenseMonitorStatusResponse> {
    const req: GetLicenseMonitorStatusRequest = create(GetLicenseMonitorStatusRequestSchema, {})
    return gatewayClient.getLicenseMonitorStatus(req)
}

/**
 * Force a refresh of the license state from the license service
 */
export async function refreshLicenseStatus(): Promise<RefreshLicenseMonitorResponse> {
    const req: RefreshLicenseMonitorRequest = create(RefreshLicenseMonitorRequestSchema, {})
    return gatewayClient.refreshLicenseMonitor(req)
}




