import { isWorkerApp } from '@/components/deployments/sandbox/deployments/release-model'
import { publicAddress } from '@/lib/hosting-address'
import { phaseIsRunning, sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import { phaseLabel, sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import type { AppDatabase } from '@/server/app-services'
import type { SandboxInstance } from '@/server/sandbox'
import type { AppStatus } from '@/server/sandbox-app'
import type { Site } from '@/server/sites'
import type { AgentNode, BucketNode } from './inventory'
import { customDomain, releaseSummary } from './release-summary'
import { resourceId } from './hosting-search'

export function appSnapshot(app: AppStatus) {
  const latest = app.history?.[0]
  if (!app.published && !app.active_release && !app.pending_release && !app.status && !latest) return null
  const active = app.active_release
  const preview = app.preview
  // Keep launch commands, variables and raw failure details out of the map cache.
  return {
    worker: isWorkerApp(app),
    releaseId: latest?.id && resourceId(latest.id) ? latest.id : undefined,
    published: app.published === true,
    preview: app.published === true && app.healthy === true && !app.worker && app.status === 'live' &&
      typeof active === 'string' && active && preview?.release_id === active
      ? { releaseId: active, ready: preview.ready === true, icon: preview.icon === true }
      : undefined,
    healthy: app.healthy,
    host: app.published ? publicAddress(app.url)?.host : undefined,
    release: releaseSummary(app),
    domain: customDomain(app.domain),
    verified: app.domain_verified === true,
    state: app.status ?? latest?.state,
    building: !!app.pending_release || app.status === 'queued' || app.status === 'building',
    failed: latest?.state === 'failed',
  }
}

export type AppSnapshot = ReturnType<typeof appSnapshot>
export type AppRead = {
  sandbox: SandboxInstance
  app: AppSnapshot
  failed?: boolean
  pending?: boolean
}

function appState(sandbox: SandboxInstance, app: AppSnapshot, worker: boolean) {
  const phase = sandboxPhase(sandbox)
  if (phase === 'error') return 'Error'
  if (phase !== 'unknown' && !phaseIsRunning(phase)) return phaseLabel(phase)
  if (app?.state === 'unhealthy' || (app?.published && app.healthy === false)) return 'Unhealthy'
  if (app?.building) return 'Building'
  if (app?.state === 'failed') return 'Failed'
  // Only a legacy label-only worker takes its status from the machine.
  if (worker && !app) return phaseIsRunning(phase) ? 'Running' : 'Unknown'
  if (!app?.published) return 'Unpublished'
  if (app.healthy === true && (!app.state || app.state === 'live')) return 'Live'
  return 'Published'
}

export type AppNode = {
  id: string
  name: string
  worker: boolean
  framework?: string
  status: string
  preview?: NonNullable<AppSnapshot>['preview']
  imageRelease?: string
  releaseId?: string
  release?: ReturnType<typeof releaseSummary>
  domain?: string
  verified?: boolean
  host?: string
  attention?: string
  databases: AppDatabase[]
}

export function buildMap(
  reads: AppRead[], databases: AppDatabase[], sites: Site[],
  agents: AgentNode[] = [], buckets: BucketNode[] = [],
) {
  // An unknown deployment keeps its named position among the apps. Only
  // a confirmed standalone sandbox belongs in the lower row.
  const sandboxes: AppRead[] = []
  const cards: (AppNode | AppRead)[] = []
  for (const read of reads) {
    const { sandbox, app } = read
    const { id, labels } = sandbox
    // A private release is authoritative. Keep the explicit worker label
    // for legacy machines without a managed release.
    const worker = app?.worker || labels?.kind === 'worker'
    if (read.pending || read.failed || (!worker && !app)) {
      sandboxes.push(read)
      if (read.pending || read.failed) cards.push(read)
      continue
    }
    const status = appState(sandbox, app, worker)
    const attention = status === 'Unhealthy' ? 'Health check failed'
      : status === 'Error' ? 'Sandbox error'
      : status === 'Failed' || app?.failed ? 'Deployment failed'
      : undefined
    cards.push({
      id, name: sandboxTitle(sandbox), worker, status, attention,
      framework: labels?.framework,
      preview: !worker && (status === 'Live' || status === 'Building') && app?.preview?.ready
        ? app.preview : undefined,
      host: worker ? undefined : app?.host,
      releaseId: app?.releaseId, release: app?.release, domain: app?.domain, verified: app?.verified,
      databases: databases.filter((db) => db.linked_apps.includes(id)),
    })
  }
  const apps = cards.filter((card) => 'databases' in card)
  return { cards, apps, databases, sandboxes, sites, agents, buckets }
}

export type HostingMap = ReturnType<typeof buildMap>

export function needsAttention(map: HostingMap) {
  return [
    ...map.apps.flatMap((app) => app.attention
      ? [{ kind: 'app' as const, id: app.id, name: app.name, reason: app.attention }]
      : []),
    ...map.agents.flatMap((agent) => agent.attention
      ? [{ kind: 'agent' as const, id: agent.id, name: agent.name, reason: agent.attention }]
      : []),
    ...map.databases.flatMap((db) => db.status === 'error' || db.status === 'storage_error'
      ? [{ kind: 'database' as const, id: db.id, name: db.name, reason: db.status === 'storage_error' ? 'Storage needs recovery' : 'Database retrying' }]
      : []),
    ...map.sandboxes.flatMap(({ sandbox }) => sandboxPhase(sandbox) === 'error'
      ? [{ kind: 'sandbox' as const, id: sandbox.id, name: sandboxTitle(sandbox), reason: 'Sandbox error' }]
      : []),
    ...map.sites.flatMap((site) => site.status === 'expired'
      ? [{ kind: 'site' as const, id: site.slug, name: site.slug, reason: 'Site expired' }]
      : []),
  ]
}
