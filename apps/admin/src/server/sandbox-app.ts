/**
 * A sandbox's published application and its deployments, as the gateway
 * serves them at /v1/sandbox/instances/{id}/app (internal/sandbox/apps).
 * The shapes follow the Go JSON tags.
 */
import { activeOrgHeaders } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { gatewayImageAddress } from '@/lib/hosting-address'

export type ReleaseState = 'queued' | 'building' | 'live' | 'failed' | 'retired' | 'unhealthy'
/** What was deployed: a GitHub checkout, a command in /workspace, or a port already listening. */
export type ReleaseKind = 'github' | 'workspace' | 'running_port'

export type Release = {
  id: string
  state: ReleaseState
  /** Why it failed, in a sentence; empty otherwise. */
  detail: string
  kind?: ReleaseKind
  /** The full commit SHA, once the checkout resolved it. `commit` is the same value. */
  commit_sha?: string
  commit?: string
  /** Read from GitHub, so only for a deployment cloned with an installation. */
  commit_author?: string
  commit_message?: string
  repo?: string
  ref?: string
  installation_id?: number
  build?: string
  start?: string
  /** A private background process has no HTTP endpoint. */
  worker?: boolean
  port: number
  health_path?: string
  minimum?: number
  rpm?: number
  /** The other sandboxes this release may run on, as chosen when it was deployed. */
  pool?: string[] | null
  /** The sandboxes the release was placed on, this one first. Empty until it is placed. */
  machines?: string[] | null
  /** The id of the user who triggered it. */
  created_by?: string
  created_at: string
  queued_at?: string
  started_at?: string
  checkout_at?: string
  build_at?: string
  readiness_at?: string
  live_at?: string
  finished_at?: string
  duration_ms?: number
  /** Names added, replaced or removed when this deployment was queued. */
  variable_changes?: string[]
}

/** One line a release's checkout, build or start printed. */
export type ReleaseLogLine = {
  /** Where this line sits in the release's output. Opaque: hand it back as `after`. */
  cursor?: string
  phase: 'checkout' | 'build' | 'start' | (string & {})
  timestamp: string
  text: string
}

export type ReleaseLogsPage = {
  lines: ReleaseLogLine[]
  /** Pass as `after` for the lines that follow. */
  next_cursor: string
  /** More lines are already waiting past this page. */
  has_more: boolean
}

export type AppTarget = { id: string; ready: boolean; wanted: boolean; detail: string }

export type AppStatus = {
  /** The application's state: its current release's, or the newest one's when nothing is published. */
  status?: ReleaseState
  url?: string
  /** A published worker is active but has no public address. */
  worker?: boolean
  published: boolean
  healthy?: boolean
  revision: number
  port?: number
  keep_running: boolean
  health_path?: string
  active_release?: string
  preview?: { release_id: string; ready: boolean; icon: boolean }
  pending_release?: string
  /** One page, newest first. The first page also carries the current release wherever it sits. */
  history?: Release[]
  /** Pass as `cursor` for the next, older page. Absent on the last page. */
  next_cursor?: string
  domain?: string
  domain_verified?: boolean
  targets?: AppTarget[]
}

export type AppSource = {
  installation_id?: number
  repo?: string
  ref?: string
  build: string
  start: string
  pool?: string[]
  minimum?: number
  rpm?: number
}

/** The read model never contains a saved secret's value. */
export type AppVariable =
  | { name: string; secret: true; value?: never; service_id?: string }
  | { name: string; secret: false; value: string; service_id?: never }

export type AppVariables = { version: string; variables: AppVariable[] }

export type AppVariableInput =
  | { name: string; secret: boolean; value: string; service_id?: never }
  | { name: 'DATABASE_URL' | 'REDIS_URL'; secret: true; service_id: string; value?: never }
export type AppVariablePatch = {
  version: string
  set?: AppVariableInput[]
  remove?: string[]
}

type PublishEndpoint = { public: true; port: number; health_path: string; keep_running: boolean }
type WorkerEndpoint = { worker: true; public: false; port?: never; health_path?: never }
type WorkerSource = Omit<AppSource, 'pool' | 'minimum' | 'rpm'> & { pool?: never; minimum?: never; rpm?: never }
type RepeatEndpoint = Pick<PublishEndpoint, 'public' | 'port'> | WorkerEndpoint

export type ReleaseAction =
  | (PublishEndpoint & { source: AppSource; variables?: AppVariablePatch })
  | (PublishEndpoint & { source?: never; variables?: never })
  | (WorkerEndpoint & { keep_running: true; source: WorkerSource; variables?: AppVariablePatch })
  | (Pick<PublishEndpoint, 'public' | 'port'> & { redeploy: string; variables: AppVariablePatch })
  | (WorkerEndpoint & { redeploy: string; variables?: AppVariablePatch })
  | (RepeatEndpoint & { rollback: string; variables?: { version: string; set?: never; remove?: never } })

export type AppAction = ReleaseAction | { domain: string } | 'unpublish'

export type AppCapabilities = {
  /** A missing resource cannot establish the whole gateway's capability. */
  missing?: boolean
  /** Application hosting is on for this gateway. */
  enabled: boolean
  /** Builds and releases from a repository or the workspace (not on Docker sandboxes). */
  managedReleases: boolean
  /** Managed releases may run as private background workers. */
  workers: boolean
  /** The plan includes deploying from private GitHub repositories. */
  privateRepoDeploy: boolean
  /** This gateway supports editing runtime variables on managed deployments. */
  variables: boolean
  appServices: boolean
  pushDeploys?: boolean
}

function appUrl(id: string) {
  return (
    getApiBaseUrl() + '/v1/sandbox/instances/' + encodeURIComponent(id) + '/app'
  )
}

export async function sandboxAppCapabilities(
  id: string,
  signal: AbortSignal,
  strict = true,
): Promise<AppCapabilities> {
  const off = { enabled: false, managedReleases: false, workers: false, privateRepoDeploy: false, variables: false, appServices: false }
  const res = await fetch(appUrl(id) + '?capabilities=1', {
    method: 'GET',
    credentials: 'include',
    headers: activeOrgHeaders(),
    cache: 'no-store',
    signal,
  })
  if (res.status === 404) return { ...off, missing: true }
  if (res.status === 403) return off
  const data = res.ok ? await res.json().catch(() => null) : null
  if (!strict && data?.enabled !== true) return off
  if (typeof data?.enabled !== 'boolean') throw new Error('Couldn’t check application hosting.')
  if (!data.enabled) return off
  return {
    enabled: true,
    // A gateway from before managed releases were reported serves them wherever hosting is on.
    managedReleases: data.managed_releases ?? true,
    workers: data.workers === true && data.managed_releases !== false,
    privateRepoDeploy: data.private_repo_deploy === true,
    variables: data.variables === true && data.managed_releases !== false,
    appServices: data.app_services === true && data.variables === true && data.managed_releases !== false,
    ...(data.push_deploys === true && data.managed_releases === true ? { pushDeploys: true } : {}),
  }
}

/** Read directly into form state. Never retain unexpected fields, including secret values. */
export async function sandboxAppVariables(id: string, signal: AbortSignal): Promise<AppVariables> {
  const response = await fetch(appUrl(id) + '/variables', {
    credentials: 'include',
    headers: activeOrgHeaders(),
    cache: 'no-store',
    signal,
  })
  const data = response.ok ? await response.json().catch(() => null) : null
  const unavailable = new SandboxAppError(
    response.status === 403 || response.status === 401
      ? 'You need permission to edit this application’s variables.'
      : 'Couldn’t load the latest variables.',
    response.status,
  )
  if (typeof data?.version !== 'string' || !Array.isArray(data.variables)) throw unavailable
  const variables: AppVariable[] = []
  for (const item of data.variables) {
    if (typeof item?.name !== 'string' || typeof item.secret !== 'boolean') throw unavailable
    if (item.service_id !== undefined) {
      if (!item.secret || !['DATABASE_URL', 'REDIS_URL'].includes(item.name) || typeof item.service_id !== 'string' || !item.service_id) throw unavailable
      variables.push({ name: item.name, secret: true, service_id: item.service_id })
    } else if (item.secret) variables.push({ name: item.name, secret: true })
    else {
      if (typeof item.value !== 'string') throw unavailable
      variables.push({ name: item.name, secret: false, value: item.value })
    }
  }
  return { version: data.version, variables }
}

// Release and history reads are shared through the query cache. Project
// the public response here so extra fields from a different gateway version
// (in particular variables and connection credentials) cannot enter it.
function fields<T extends object, K extends keyof T>(row: T, keys: K[]): Pick<T, K> {
  const result = {} as Pick<T, K>
  for (const key of keys) if (Object.hasOwn(row, key)) result[key] = row[key]
  return result
}

function releaseFields(row: Release): Release {
  return fields(row, [
    'id', 'state', 'detail', 'kind', 'commit_sha', 'commit', 'commit_author', 'commit_message', 'repo',
    'ref', 'installation_id', 'build', 'start', 'worker', 'port', 'health_path', 'minimum', 'rpm',
    'pool', 'machines', 'created_by', 'created_at', 'queued_at', 'started_at', 'checkout_at', 'build_at',
    'readiness_at', 'live_at', 'finished_at', 'duration_ms', 'variable_changes',
  ])
}

function appFields(row: AppStatus): AppStatus {
  return {
    ...fields(row, [
      'status', 'url', 'worker', 'published', 'healthy', 'revision', 'port', 'keep_running', 'health_path',
      'active_release', 'pending_release', 'next_cursor', 'domain', 'domain_verified',
    ]),
    ...(row.preview && { preview: fields(row.preview, ['release_id', 'ready', 'icon']) }),
    ...(row.history && { history: row.history.map(releaseFields) }),
    ...(row.targets && { targets: row.targets.map((target) => fields(target, ['id', 'ready', 'wanted', 'detail'])) }),
  }
}

export async function sandboxApp(
  id: string,
  action?: AppAction,
  signal?: AbortSignal,
  page?: { cursor?: string; limit?: number },
): Promise<AppStatus> {
  const method = action === 'unpublish' ? 'DELETE' : action ? 'POST' : 'GET'
  const query = new URLSearchParams()
  if (method === 'GET' && page?.cursor) query.set('cursor', page.cursor)
  if (method === 'GET' && page?.limit) query.set('limit', String(page.limit))
  const result = await fetch(appUrl(id) + (query.size ? '?' + query : ''), {
    credentials: 'include',
    headers: { ...activeOrgHeaders(), ...(method === 'POST' && { 'Content-Type': 'application/json' }) },
    method,
    signal,
    cache: 'no-store',
    body: method === 'POST' ? JSON.stringify(action) : undefined,
  })
  // A proxy or gateway might reflect part of a submitted value in its error.
  // Never parse or surface the body of a failed variable write.
  const sensitive = typeof action === 'object' && 'variables' in action && !!action.variables
  const data = sensitive && !result.ok ? null : await result.json().catch(() => null)
  if (sensitive && (!result.ok || typeof data?.published !== 'boolean')) {
    const message =
      result.status === 409 || result.status === 412
        ? 'The deployment or its variables changed. Reload and review the latest settings before deploying.'
        : result.status === 403 || result.status === 401
          ? 'You don’t have permission to deploy with these settings.'
          : result.status === 429
            ? 'Database link capacity reached. Check running deployments and standby replicas.'
          : result.status === 400 || result.status === 413
            ? 'Check the deployment settings and variable limits. All names and values together can use up to 64 KiB, including saved secrets.'
            : 'Couldn’t confirm the deployment. Check the deployment list before trying again.'
    throw new SandboxAppError(message, result.status)
  }
  if (!result.ok || typeof data?.published !== 'boolean')
    throw new SandboxAppError(
      (action && data?.error) ||
        'Unable to load application hosting (HTTP ' + result.status + ').',
      result.status,
    )
  return appFields(data)
}

/** A failed request, with the HTTP status that came back. */
export class SandboxAppError extends Error {
  constructor(message: string, readonly status: number) {
    super(message)
  }
}

function releaseUrl(id: string, releaseId: string) {
  return appUrl(id) + '/releases/' + encodeURIComponent(releaseId)
}

// Only a gateway-issued release id can select these two fixed resources.
// Never use the app's public URL or an image address from its metadata.
export function releaseImageUrl(id: string, releaseId: string, kind: 'preview' | 'icon') {
  if (!id || id === '..' || id === '.' || !/^[a-z0-9_-]{1,128}$/i.test(releaseId)) return
  return gatewayImageAddress(releaseUrl(id, releaseId) + '/' + kind, getApiBaseUrl())
}

/** One release by id, or null when this sandbox has no such release. */
export async function sandboxRelease(
  id: string,
  releaseId: string,
  signal?: AbortSignal,
): Promise<Release | null> {
  const result = await fetch(releaseUrl(id, releaseId), {
    credentials: 'include',
    headers: activeOrgHeaders(),
    cache: 'no-store',
    signal,
  })
  if (result.status === 404) return null
  const data = await result.json().catch(() => null)
  if (!result.ok || typeof data?.id !== 'string')
    throw new SandboxAppError(
      'Unable to load this deployment (HTTP ' + result.status + ').',
      result.status,
    )
  return releaseFields(data)
}

/**
 * What a release's commands printed, a page at a time, oldest first. `after`
 * is the last page's `next_cursor`; leave it out for the start.
 */
export async function sandboxReleaseLogs(
  id: string,
  releaseId: string,
  after?: string,
  signal?: AbortSignal,
): Promise<ReleaseLogsPage> {
  const query = after ? '?after=' + encodeURIComponent(after) : ''
  const result = await fetch(releaseUrl(id, releaseId) + '/logs' + query, {
    credentials: 'include',
    headers: activeOrgHeaders(),
    cache: 'no-store',
    signal,
  })
  const data = await result.json().catch(() => null)
  if (!result.ok || !Array.isArray(data?.lines))
    throw new SandboxAppError(
      data?.error || 'Unable to load the build output (HTTP ' + result.status + ').',
      result.status,
    )
  return data
}
