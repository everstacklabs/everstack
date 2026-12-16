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

export async function hostingPolicy(signal: AbortSignal): Promise<HostingPolicy> {
  const base = getApiBaseUrl() + '/v1/hosting/'
  const request = { signal, credentials: 'include', headers: activeOrgHeaders(), cache: 'no-store', redirect: 'error' } as const
  const unreadable = new Error('Couldn’t check production access.')
  const response = await fetch(base + 'capabilities', request)
  // Gateways predating projects have no production placements.
  if (response.status === 404) return { edit: 'all', remove: true }
  const caps = response.ok ? await response.json().catch(() => null) : null
  if (typeof caps?.enabled !== 'boolean') throw unreadable
  if (!caps.enabled) return { edit: 'all', remove: true }
  const edit = new Set<string>()
  const remove = caps.can_delete === true
  if (caps.can_write !== true) return { edit, remove: false }
  if (caps.can_change_production === true) return { edit: 'all', remove }
  const seen = new Set<string>()
  let cursor = ''
  do {
    if (seen.has(cursor) || seen.size >= 100) throw unreadable
    seen.add(cursor)
    const page = await fetch(base + 'unplaced' + (cursor ? '?after=' + encodeURIComponent(cursor) : ''), request)
    const data = page.ok ? await page.json().catch(() => null) : null
    if (!Array.isArray(data?.resources) || (data.next !== undefined && typeof data.next !== 'string')) throw unreadable
    for (const resource of data.resources) {
      if (typeof resource?.id !== 'string') continue
      if (['app', 'worker', 'sandbox'].includes(resource.kind)) edit.add('machine/' + resource.id)
      if (['postgres', 'redis'].includes(resource.kind)) edit.add('database/' + resource.id)
    }
    cursor = data.next
  } while (cursor)
  return { edit, remove }
}
