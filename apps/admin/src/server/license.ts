import { createServerTransport } from '@/server'
import { createClientFor, create } from '@everstack/client'
import { getApiBaseUrl } from '@/lib/api-url'
import { GatewayService } from '@everstack/proto/everstack/gateway/v1/gateway_service_pb'
import type {
    GetGatewayInstanceStatusRequest,
    GetGatewayInstanceStatusResponse,
} from '@everstack/proto/everstack/gateway/v1/gateway_pb'
import {
    GetGatewayInstanceStatusRequestSchema,
} from '@everstack/proto/everstack/gateway/v1/gateway_pb'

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
 * Force a refresh of the license state from the license service
 */


