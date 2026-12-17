import { activeOrgHeaders } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { hostingFeatureKeys, type ProjectCapabilities as ParsedCapabilities } from '@/lib/hosting-capabilities'

// Existing navigation snapshots can still carry the original six fields.
// Fresh API reads always supply the typed feature lookup.
export type ProjectCapabilities = Omit<ParsedCapabilities, 'feature'> & { feature?: ParsedCapabilities['feature'] }

export function bucketAccess(caps?: ProjectCapabilities) {
  const read = !!caps?.enabled && caps.redesign && caps.feature?.('buckets') === true
  const production = read && caps.production
  const write = production && caps.feature?.('can_write_buckets') === true
  const deleteFiles = production && caps.feature?.('can_delete_bucket_files') === true
  const remove = production && caps.remove && caps.feature?.('can_delete_buckets') === true
  // Never share expanded data with the legacy reader or a previous role.
  const mode = read ? ['products', production, write, deleteFiles, remove].join('/') : undefined
  return { read, write, deleteFiles, remove, mode }
}

// Expanded maps and directory pages can contain several independently gated
// products. Losing either grant must also retire the combined query.
export function productAccess(caps?: ProjectCapabilities) {
  const bucket = bucketAccess(caps)
  const sites = caps?.enabled === true && caps.redesign && caps.feature?.('product_placements') === true &&
    caps.feature('sites') === true
  const canPlaceSites = sites && caps.write && caps.production && caps.place && caps.feature?.('can_place_sites') === true
  const mode = sites ? ['sites', caps.production, canPlaceSites, caps.remove, bucket.mode].join('/') : bucket.mode
  const duplicates = sites && caps.feature?.('duplicate_review') === true
  return { buckets: bucket.read, sites, canPlaceSites, mode, duplicates }
}

export type ProductAccess = ReturnType<typeof productAccess>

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

export async function projectCapabilities(signal: AbortSignal, previouslyListed = false): Promise<ParsedCapabilities> {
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
  // Keep only known, explicitly enabled flags. Never retain the response body
  // (which may also contain unrelated or malformed fields) in the query cache.
  const features = new Set(hostingFeatureKeys.filter((key) => enabled && caps[key] === true))
  return {
    redesign: caps.hosting_redesign === true,
    enabled,
    write,
    production,
    place: production && caps.can_place === true,
    remove: enabled && caps.can_delete === true,
    feature: (key) => features.has(key),
  }
}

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
