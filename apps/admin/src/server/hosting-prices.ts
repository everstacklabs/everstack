import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { parseHostingPrices } from '@/lib/hosting-quote'
import { hostingRequest } from './hosting-policy'

export const utcMonth = (date = new Date()) => date.toISOString().slice(0, 7)

// The projection includes the caller's sandbox terms. A response that
// crosses an organization switch or a UTC month boundary is unusable.
export async function readHostingPrices(signal: AbortSignal, base: string, org: string | null, month: string) {
  const current = () => base === getApiBaseUrl() && org === getActiveOrgId() && month === utcMonth()
  if (!current()) return null
  const request = hostingRequest(signal, 5_000)
  const response = await fetch(base + '/v1/hosting/prices', { ...request, method: 'GET' })
  const value: unknown = response.status === 200 ? await response.json().catch(() => null) : null
  request.signal.throwIfAborted()
  return current() ? parseHostingPrices(value, month) : null
}
