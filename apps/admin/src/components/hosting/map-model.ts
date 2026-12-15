import { phaseIsRunning, sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import { phaseLabel, sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import type { AppDatabase } from '@/server/app-services'
import type { SandboxInstance } from '@/server/sandbox'
import type { AppStatus } from '@/server/sandbox-app'
import type { Site } from '@/server/sites'

// The gateway issues origin-only app addresses. Reject credentials, signed
// links and paths, including those a URL parser would silently normalize.
export function publicAddress(value: unknown) {
  if (typeof value !== 'string' || !/^https:\/\/[a-z0-9.-]+(?::\d+)?\/?$/i.test(value)) return
  try {
    const url = new URL(value)
    if (url.protocol === 'https:' && url.hostname) return { href: url.href, host: url.host }
  } catch {
    return
  }
}

export function appSnapshot(app: AppStatus) {
  const latest = app.history?.[0]
  if (!app.published && !app.active_release && !app.pending_release && !app.status && !latest) return null
  // Keep source, commands, commit metadata and health details out of the map cache.
  return {
    published: app.published === true,
    healthy: app.healthy,
    address: publicAddress(app.url),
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
}

function appState(sandbox: SandboxInstance, app: AppSnapshot, worker: boolean) {
  const phase = sandboxPhase(sandbox)
  if (phase === 'error') return 'Error'
  if (phase !== 'unknown' && !phaseIsRunning(phase)) return phaseLabel(phase)
  if (app?.state === 'unhealthy' || (app?.published && app.healthy === false)) return 'Unhealthy'
  if (app?.building) return 'Building'
  if (app?.state === 'failed') return 'Failed'
  if (worker) return phaseIsRunning(phase) ? 'Running' : 'Unknown'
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
  preview?: string
  host?: string
  attention?: string
  databases: AppDatabase[]
}

export function buildMap(reads: AppRead[], databases: AppDatabase[], sites: Site[]) {
  const apps: AppNode[] = []
  const sandboxes: AppRead[] = []
  for (const read of reads) {
    const { sandbox, app } = read
    const { id, labels } = sandbox
    // Workers are explicitly labelled sandboxes. No deployment is also
    // a normal sandbox, and an absent URL alone does not imply a worker.
    const worker = labels?.kind === 'worker'
    if (!worker && !app) {
      sandboxes.push(read)
      continue
    }
    const status = appState(sandbox, app, worker)
    const attention = status === 'Unhealthy' ? 'Health check failed'
      : status === 'Error' ? 'Sandbox error'
      : status === 'Failed' || app?.failed ? 'Deployment failed'
      : undefined
    apps.push({
      id, name: sandboxTitle(sandbox), worker, status, attention,
      framework: labels?.framework,
      host: !worker ? app?.address?.host : undefined,
      preview: status === 'Live' ? app?.address?.href : undefined,
      databases: databases.filter((db) => db.linked_apps.includes(id)),
    })
  }
  return { apps, databases, sandboxes, sites }
}

export type HostingMap = ReturnType<typeof buildMap>

export function needsAttention(map: HostingMap) {
  return [
    ...map.apps.flatMap((app) => app.attention
      ? [{ kind: app.worker ? 'sandbox' as const : 'app' as const, id: app.id, name: app.name, reason: app.attention }]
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
