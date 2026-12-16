import { activeOrgHeaders } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'

// The first projects API only creates Production. A member can still edit
// unplaced resources. Match both kind and id (service and machine ids can
// overlap), and never treat a failed or incomplete read as permission.
type Scope = 'all' | ReadonlySet<string>
export type HostingPolicy = { edit: Scope; remove: boolean }

export function allows(policy: HostingPolicy | undefined, kind: 'machine' | 'database', id: string) {
  return policy?.edit === 'all' || policy?.edit.has(kind + '/' + id) === true
}

const unreadable = () => new Error('Couldn’t check production access.')

export function hostingRequest(scope: AbortSignal, timeout = 15_000) {
  const signal = AbortSignal.any([scope, AbortSignal.timeout(timeout)])
  return { signal, credentials: 'include', headers: activeOrgHeaders(), cache: 'no-store', redirect: 'error' } as const
}

export async function projectCapabilities(signal: AbortSignal, previouslyListed = false) {
  const options = hostingRequest(signal)
  const response = await fetch(getApiBaseUrl() + '/v1/hosting/capabilities', options)
  // Gateways predating projects have no production placements.
  const caps = response.status === 404 ? { enabled: false, hosting_redesign: false }
    : response.ok ? await response.json().catch(() => null) : null
  options.signal.throwIfAborted()
  // Missing or malformed flags cannot revoke an existing rollout decision.
  // Initial reads and older gateways still default to the original console.
  if (previouslyListed && typeof caps?.hosting_redesign !== 'boolean') throw unreadable()
  if (typeof caps?.enabled !== 'boolean' && !(previouslyListed && caps?.hosting_redesign === false)) throw unreadable()
  const enabled = caps.enabled === true
  const write = enabled && caps.can_write === true
  const production = write && caps.can_change_production === true
  return {
    redesign: caps.hosting_redesign === true,
    enabled,
    write,
    production,
    place: production && caps.can_place === true,
    remove: enabled && caps.can_delete === true,
  }
}

export type ProjectCapabilities = Awaited<ReturnType<typeof projectCapabilities>>

export async function hostingPolicy(signal: AbortSignal, known?: ProjectCapabilities): Promise<HostingPolicy> {
  const caps = known ?? await projectCapabilities(signal)
  if (!caps.enabled) return { edit: 'all', remove: true }
  const edit = new Set<string>()
  const remove = caps.remove
  if (!caps.write) return { edit, remove: false }
  if (caps.production) return { edit: 'all', remove }
  const base = getApiBaseUrl() + '/v1/hosting/'
  const request = hostingRequest(signal)
  const seen = new Set<string>()
  let cursor = ''
  do {
    if (seen.has(cursor) || seen.size >= 100) throw unreadable()
    seen.add(cursor)
    const page = await fetch(base + 'unplaced' + (cursor ? '?after=' + encodeURIComponent(cursor) : ''), request)
    const data = page.ok ? await page.json().catch(() => null) : null
    if (!Array.isArray(data?.resources) || (data.next !== undefined && typeof data.next !== 'string')) throw unreadable()
    for (const resource of data.resources) {
      if (typeof resource?.id !== 'string') continue
      if (['app', 'worker', 'sandbox'].includes(resource.kind)) edit.add('machine/' + resource.id)
      if (['postgres', 'redis'].includes(resource.kind)) edit.add('database/' + resource.id)
    }
    cursor = data.next
  } while (cursor)
  return { edit, remove }
}
