import { z } from 'zod'
import { getApiBaseUrl } from '@/lib/api-url'
import { hostingRequest, type ProductAccess } from './hosting-policy'
import {
  componentName, componentSlug, placementId, type PlacedSite, type SiteComponent, type UnplacedSite,
} from './hosting-products'
import {
  listProjectServices, ProjectError, projectSchema, readProduction, unplacedProducts, type Project,
} from './hosting-projects'

type Destination = { request_id: string; destination: Project; name: string; slug: string }
export type SiteChange =
  | (Destination & { action: 'place'; site: UnplacedSite; automation_acknowledged: true })
  | (Destination & { action: 'move'; source: Project; item: PlacedSite })
  | { action: 'detach'; source: Project; item: SiteComponent }

const revision = z.number().int().positive().safe()
const placed = z.object({
  component_id: placementId, placement_id: placementId, kind: z.literal('site'), revision,
})
const moved = placed.extend({ source_revision: revision })
const project = projectSchema.extend({ id: placementId, production_id: placementId })

function failure(status: number) {
  switch (status) {
    case 400: return new ProjectError('Check the name and website selection, then try again.')
    case 401:
    case 403: return new ProjectError('Your access changed. Check your permissions before continuing.', 'denied')
    case 404: return new ProjectError('The website or project is no longer available. Check Projects.', 'missing')
    case 409: return new ProjectError('The project or website changed. Reload and review your selection.', 'changed')
    case 503: return new ProjectError('Website placement is temporarily unavailable.', 'unknown')
    default: return new ProjectError('Couldn’t confirm the change. Check the project before trying again.', 'unknown')
  }
}

function requestFor(change: SiteChange) {
  const projectScope = change.action === 'place' ? change.destination : change.source
  if (!project.safeParse(projectScope).success) throw failure(400)
  let path = '/v1/hosting/projects/' + projectScope.id + '/environments/' + projectScope.production_id + '/placements'
  const revision = projectScope.revision
  if (change.action !== 'place') {
    if (change.item.kind !== 'site' || !placementId.safeParse(change.item.id).success ||
      !placementId.safeParse(change.item.placement_id).success) throw failure(400)
    path += '/' + change.item.id
    if (change.action === 'detach') {
      return { path, method: 'DELETE', body: { revision, placement_id: change.item.placement_id } }
    }
  }
  const { request_id, name, slug } = change
  if (!placementId.safeParse(request_id).success || !componentName.safeParse(name).success ||
    !componentSlug.safeParse(slug).success) throw failure(400)
  if (change.action === 'place') {
    if (change.automation_acknowledged !== true || change.site.kind !== 'site' ||
      !placementId.safeParse(change.site.id).success) throw failure(400)
    return { path, method: 'POST', body: {
      request_id, revision, site_id: change.site.id, slug, name, automation_acknowledged: true,
    } }
  }
  const destination = change.destination
  if (change.item.placement !== 'placed' || !placementId.safeParse(change.item.product_id).success ||
    !project.safeParse(destination).success || destination.id === projectScope.id ||
    destination.production_id === projectScope.production_id) throw failure(400)
  return { path: path + '/move', method: 'POST', body: {
    request_id, revision, placement_id: change.item.placement_id, destination_project_id: destination.id,
    destination_environment_id: destination.production_id, destination_revision: destination.revision, slug, name,
  } }
}

// Never pass the dashboard projection, a native slug, or the caller's scope
// through as a write body. An unreadable 200 may have committed.
export async function changeSite(change: SiteChange, signal: AbortSignal) {
  const { path, method, body } = requestFor(change)
  signal.throwIfAborted()
  const options = hostingRequest(signal)
  const response = await fetch(getApiBaseUrl() + path, {
    ...options, method, headers: { ...options.headers, 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  })
  options.signal.throwIfAborted()
  if (response.status !== 200) throw failure(response.status)
  const data: unknown = await response.json().catch(() => null)
  options.signal.throwIfAborted()
  if (change.action === 'detach') {
    const result = project.safeParse(data)
    if (!result.success || result.data.id !== change.source.id || result.data.production_id !== change.source.production_id ||
        result.data.revision <= change.source.revision) throw failure(0)
    return
  }
  if (change.action === 'move') {
    const result = moved.safeParse(data)
    if (!result.success || result.data.source_revision <= change.source.revision ||
      result.data.revision <= change.destination.revision || result.data.component_id === change.item.id ||
      result.data.placement_id === change.item.placement_id) throw failure(0)
    return result.data.component_id
  }
  const result = placed.safeParse(data)
  if (!result.success || result.data.revision <= change.destination.revision) throw failure(0)
  return result.data.component_id
}

async function checkedMap(expected: Project, access: ProductAccess, signal: AbortSignal) {
  const latest = await readProduction(expected.slug, signal, access)
  if (latest.truncated || latest.project.id !== expected.id || latest.id !== expected.production_id) throw failure(404)
  return latest
}

// Only offer an exact POST replay if both ends still match the original
// selection. Directory and map reads can straddle an independent move.
export async function checkSiteChange(change: SiteChange, access: ProductAccess, signal: AbortSignal) {
  const [from, to, directory, inventory] = await Promise.all([
    change.action !== 'place' ? checkedMap(change.source, access, signal) : undefined,
    change.action !== 'detach' ? checkedMap(change.destination, access, signal) : undefined,
    listProjectServices(signal, access), unplacedProducts(signal, access.duplicates),
  ])
  signal.throwIfAborted()
  const previous = change.action !== 'place' ? change.item : undefined
  const sourceItem = from?.components.find((row) => row.id === previous?.id)
  if (change.action === 'detach') {
    if (!sourceItem && !from?.components.some((row) => row.kind === 'site' && row.placement_id === change.item.placement_id)) {
      return { done: true } as const
    }
    // The same body is safe to send again only while nothing else moved.
    if (sourceItem?.kind === 'site' && sourceItem.placement_id === change.item.placement_id &&
      from?.project.revision === change.source.revision) return { done: false } as const
    throw failure(409)
  }
  const id = change.action === 'place' ? change.site.id : change.item.product_id
  const entries = directory.filter((row) => row.kind === 'site' && row.target_id === id)
  const loose = inventory.sites?.find((row) => row.id === id)
  const target = to?.components.find((row) => row.kind === 'site' && row.product_id === id)
  const entry = entries[0]
  if (target && !sourceItem && !loose && entries.length === 1 && entry.kind === 'site' &&
    entry.project_id === to?.project.id && entry.project_slug === to.project.slug && entry.component_id === target.id &&
    target.name === change.name && target.slug === change.slug) {
    return { done: true, component: target.id } as const
  }
  const unchanged = change.action === 'place'
    ? !entries.length && loose?.product.slug === change.site.product.slug
    : !loose && entries.length === 1 && entry.kind === 'site' && entry.component_id === change.item.id &&
      entry.project_id === change.source.id && entry.project_slug === change.source.slug &&
      from?.project.revision === change.source.revision && sourceItem?.kind === 'site' &&
      sourceItem.product_id === id && sourceItem.placement_id === change.item.placement_id
  if (!target && unchanged && to?.project.revision === change.destination.revision) return { done: false } as const
  throw failure(409)
}
