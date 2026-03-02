import { createServerTransport } from '@/server'
import { createClientFor, create } from '@everstack/client'
import { getApiBaseUrl } from '@/lib/api-url'
import { OrganizationService } from '@everstack/proto/everstack/org/v1/org_service_pb'
import {
  ListOrganizationsRequestSchema,
  UpdateOrganizationRequestSchema,
} from '@everstack/proto/everstack/org/v1/org_pb'
import type {
  ListOrganizationsResponse,
  UpdateOrganizationResponse,
} from '@everstack/proto/everstack/org/v1/org_pb'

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

const organizationClient = createClientFor(OrganizationService)(transport)

export async function listOrganizations(): Promise<ListOrganizationsResponse> {
  const req = create(ListOrganizationsRequestSchema, {})
  return organizationClient.listOrganizations(req)
}

export async function updateOrganization(params: {
  organizationId: string
  name?: string
  billingEmail?: string
}): Promise<UpdateOrganizationResponse> {
  const req = create(UpdateOrganizationRequestSchema, {
    organizationId: params.organizationId,
    name: params.name,
    billingEmail: params.billingEmail,
  })

  return organizationClient.updateOrganization(req)
}
