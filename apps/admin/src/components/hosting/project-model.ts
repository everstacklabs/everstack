import type { AppDatabase } from '@/server/app-services'
import type { SandboxInstance } from '@/server/sandbox'
import { imageWords, sandboxSpec, specWords } from '@/components/deployments/sandbox/sandbox-model'
import { sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import type { Component, Environment, Inventory, Placement, Resource } from '@/server/hosting-projects'
import type { SiteSummary } from '@/server/hosting-products'
import { publicAddress } from '@/lib/hosting-address'
import { mainApp } from './map-facts'
import { buildMap, type AppNode } from './map-model'
import { customDomain } from './release-summary'

export const kinds = {
  app: 'App', worker: 'Worker', postgres: 'Postgres', redis: 'Redis', sandbox: 'Sandbox', bucket: 'File storage', site: 'Website',
}

export function siteStatus(site?: SiteSummary) {
  return !site ? 'Missing' : site.status === 'disabled' ? 'Disabled' : site.current_version ? 'Published' : 'Unpublished'
}

export const serviceNames = new Intl.ListFormat('en-GB')

export function isDatabase(item: Pick<Component, 'kind'>) {
  return item.kind === 'postgres' || item.kind === 'redis'
}

export function componentResource(item: Component) {
  // Missing websites still have a scoped grouping that can be detached.
  if (item.kind === 'site') return 'site/' + item.id
  if (item.placement !== 'placed') return
  // A slash cannot occur in a sandbox ID. Keep the component namespace
  // distinct even for callers that only distinguish machines and databases.
  if (item.kind === 'bucket') return 'bucket/' + item.id
  return isDatabase(item) ? item.service_id : item.sandbox_id
}

export function containsResource(environment: Environment, resource: Pick<Resource, 'id' | 'kind'>) {
  return environment.components.some((item) =>
    item.kind !== 'bucket' && item.kind !== 'site' && isDatabase(resource) === isDatabase(item) && componentResource(item) === resource.id)
}

export function suggestedApps(inventory: Inventory, repository: string) {
  const ids = new Set(inventory.suggestions.find((item) => item.repository === repository)?.sandbox_ids)
  return inventory.resources.filter((item) => (item.kind === 'app' || item.kind === 'worker') && ids.has(item.id))
}

export function validName(name: string) {
  return !!name.trim() && new TextEncoder().encode(name.trim()).length <= 96 && !/\p{Cc}/u.test(name)
}

// The server allocates project slugs. New components need a unique slug in the placement request.
export function componentSlug(kind: Component['kind'], name: string, taken: Set<string>) {
  let base = name.trim().toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')
  if (!/^[a-z].+/.test(base)) base = kind + (base && '-' + base)
  const candidate = (suffix = '') => base.slice(0, 48 - suffix.length).replace(/-+$/, '') + suffix
  let slug = candidate()
  for (let i = 2; taken.has(slug); i++) slug = candidate('-' + i)
  return slug
}

export function placement(resource: Resource, taken: Set<string>, name = resource.name): Placement {
  const slug = componentSlug(resource.kind, name, taken)
  return { name: name.trim(), slug, ...(isDatabase(resource) ? { service_id: resource.id } : { sandbox_id: resource.id }) }
}

function appNode(item: Component, id: string, databases: AppDatabase[]): AppNode & { serving: boolean } {
  const app = item.app
  const worker = item.kind === 'worker'
  const serving = app?.serving_release
  const healthy = serving && app.healthy === true
  const status = serving && app.healthy === false ? 'Unhealthy'
    : app?.pending_release ? 'Building'
    : healthy ? 'Live'
    : serving ? 'Published'
    : app?.last_failure ? 'Failed' : 'Not deployed'
  const domain = !worker ? customDomain(app?.verified_domain) : undefined
  return {
    id, name: item.name, worker, status,
    host: !worker ? publicAddress(app?.url)?.host : undefined,
    domain, verified: !!domain,
    serving: !!serving, releaseId: serving ?? app?.pending_release ?? app?.last_failure,
    imageRelease: !worker && healthy ? serving : undefined,
    attention: status === 'Unhealthy' ? 'Health check failed' : status === 'Failed' ? 'Deployment failed' : undefined,
    databases: databases.filter((db) => db.linked_apps.includes(id)),
  }
}

export function machineMark(machine: SandboxInstance) {
  const phase = sandboxPhase(machine)
  return {
    framework: machine.labels?.framework,
    ubuntu: /^ubuntu(?: |$)/i.test(imageWords(machine.image).name),
    spec: specWords(sandboxSpec(machine)),
    ...(phase !== 'unknown' && { phase }),
    since: machine.archivedAt || machine.stoppedAt || undefined,
  }
}

export type MachineMarks = ReadonlyMap<string, ReturnType<typeof machineMark>>

export function projectMap(environment: Environment, marks?: MachineMarks) {
  const { components, links } = environment
  const placed = components.filter(componentResource)
  const buckets = placed.filter((item) => item.kind === 'bucket')
  const sites = components.filter((item) => item.kind === 'site')
  const byId = new Map(placed.map((item) => [item.id, item]))
  const databases = placed.flatMap(({ service_id, database_status, kind, name }): AppDatabase[] => {
    if (!service_id || !database_status || (kind !== 'postgres' && kind !== 'redis')) return []
    const linked_apps = links.flatMap((link) => {
      const app = byId.get(link.component_id)
      return !link.outside_environment && link.service_id === service_id && app?.sandbox_id ? [app.sandbox_id] : []
    })
    return [{ id: service_id, name, kind, status: database_status, linked_apps }]
  })
  const apps = placed.flatMap((item) => item.sandbox_id && (item.kind === 'app' || item.kind === 'worker')
    ? [{ ...appNode(item, item.sandbox_id, databases), framework: marks?.get(item.sandbox_id)?.framework }] : []
  )
  const sandboxes = placed.flatMap((item) => item.sandbox_id && item.kind === 'sandbox'
    ? [{ id: item.sandbox_id, name: item.name, mark: marks?.get(item.sandbox_id) }] : [])
  const missing = components.filter((item) => !componentResource(item))
  const outside = links.flatMap((link) => {
    const item = byId.get(link.component_id)
    return link.outside_environment && item ? [{ ...link, name: item.name }] : []
  })
  const main = mainApp(apps)
  const primary = main ?? apps.find((app) => app.status === 'Live') ?? apps.find((app) => app.serving)
  return { map: { ...buildMap([], databases, []), cards: apps, apps }, main, primary, sandboxes, buckets, sites, missing, outside }
}

export type ProjectMap = ReturnType<typeof projectMap>
