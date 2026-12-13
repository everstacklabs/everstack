/**
 * A sandbox's published application and its deployments, as the gateway
 * serves them at /v1/sandbox/instances/{id}/app (internal/sandbox/apps).
 * The shapes follow the Go JSON tags.
 */
import { getApiBaseUrl } from '@/lib/api-url'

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
  published: boolean
  healthy?: boolean
  revision: number
  port?: number
  keep_running: boolean
  health_path?: string
  active_release?: string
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

export type AppAction =
  | {
      public: true
      port: number
      health_path: string
      keep_running: boolean
      source?: AppSource
    }
  | { domain: string }
  | { rollback: string; port: number; public: true }
  | 'unpublish'

export type AppCapabilities = {
  /** Application hosting is on for this gateway. */
  enabled: boolean
  /** Builds and releases from a repository or the workspace (not on Docker sandboxes). */
  managedReleases: boolean
  /** The plan includes deploying from private GitHub repositories. */
  privateRepoDeploy: boolean
}

function appUrl(id: string) {
  return (
    getApiBaseUrl() + '/v1/sandbox/instances/' + encodeURIComponent(id) + '/app'
  )
}

export async function sandboxAppCapabilities(
  id: string,
  signal: AbortSignal,
): Promise<AppCapabilities> {
  const off = { enabled: false, managedReleases: false, privateRepoDeploy: false }
  const res = await fetch(appUrl(id) + '?capabilities=1', {
    method: 'GET',
    credentials: 'include',
    cache: 'no-store',
    signal,
  })
  if (!res.ok) return off
  const data = await res.json().catch(() => null)
  if (data?.enabled !== true) return off
  return {
    enabled: true,
    // A gateway from before managed releases were reported serves them wherever hosting is on.
    managedReleases: data.managed_releases ?? true,
    privateRepoDeploy: data.private_repo_deploy === true,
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
    method,
    signal,
    cache: 'no-store',
    ...(method === 'POST'
      ? {
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(action),
        }
      : {}),
  })
  const data = await result.json().catch(() => null)
  if (!result.ok || typeof data?.published !== 'boolean')
    throw new Error(
      data?.error ||
        'Unable to load application hosting (HTTP ' + result.status + ').',
    )
  return data
}

/** A failed read, with the HTTP status that came back. */
export class SandboxAppError extends Error {
  constructor(message: string, readonly status: number) {
    super(message)
  }
}

function releaseUrl(id: string, releaseId: string) {
  return appUrl(id) + '/releases/' + encodeURIComponent(releaseId)
}

/** One release by id, or null when this sandbox has no such release. */
export async function sandboxRelease(
  id: string,
  releaseId: string,
  signal?: AbortSignal,
): Promise<Release | null> {
  const result = await fetch(releaseUrl(id, releaseId), {
    credentials: 'include',
    cache: 'no-store',
    signal,
  })
  if (result.status === 404) return null
  const data = await result.json().catch(() => null)
  if (!result.ok || typeof data?.id !== 'string')
    throw new SandboxAppError(
      data?.error || 'Unable to load this deployment (HTTP ' + result.status + ').',
      result.status,
    )
  return data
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
