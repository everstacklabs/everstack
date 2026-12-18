import { getApiBaseUrl } from '@/lib/api-url'
import { hostingRequest } from './hosting-policy'

// Wire shapes of /v1/hosting/me/visit and /v1/hosting/scopes/{overview,nav}.
// The gateway only lists what the caller may read; a missing kind is absent.

export type DeploymentGroup = 'needs_you' | 'changed' | 'quiet'

export type DeploymentRule =
  | ''
  | 'failing'
  | 'release_failed'
  | 'shipped'
  | 'variable_changed'
  | 'added'
  | 'linked'
  | 'unlinked'
  | 'published'
  | 'created'

export type DeploymentKind = 'app' | 'worker' | 'sandbox' | 'postgres' | 'redis' | 'site' | 'bucket' | 'function'

export type RequestCount = { requests: number; failed: number }

export type DeploymentCard = {
  group: DeploymentGroup
  rule?: DeploymentRule
  new?: boolean
  thing: {
    kind: DeploymentKind
    id: string
    name: string
    project?: { id: string; slug: string; name: string }
    environment?: string
    preview?: boolean
    image?: string
    /** The app's framework label (next, vite), for its logo. */
    framework?: string
  }
  status?: string
  asleep?: boolean
  /** A private machine the caller may not open: only name, kind and status. */
  restricted?: boolean
  at?: string
  actor?: string
  variable?: string
  release?: { id: string; at: string }
  since_release?: RequestCount
  last_hour?: RequestCount
  day?: RequestCount
  preview_release?: string
  /** The release whose stored app icon may be shown in place of the framework logo. */
  icon_release?: string
  /** How many machines the serving release asks to serve it. */
  copies?: number
  bytes?: number
  objects?: number
  files?: number
  published_at?: string
}

export type DeploymentsOverview = {
  now: string
  last_visit?: string | null
  since: string
  cards: DeploymentCard[]
  truncated?: boolean
}

export type DeploymentsNavItem = { count: number; needs_you?: number }

export type DeploymentsNavCounts = {
  items: Partial<Record<'projects' | 'sandboxes' | 'functions' | 'sites' | 'storage', DeploymentsNavItem>>
  needs_you?: number
}

async function read<T>(signal: AbortSignal, path: string, method: 'GET' | 'POST' = 'GET'): Promise<T> {
  const request = hostingRequest(signal)
  // A POST is a cookie write: the gateway's cross-site guard wants JSON.
  const headers = method === 'POST' ? { ...request.headers, 'Content-Type': 'application/json' } : request.headers
  const response = await fetch(getApiBaseUrl() + path, { ...request, headers, method })
  if (!response.ok) throw new Error(response.status === 404 ? 'Deployments is not available here.' : 'Couldn’t load Deployments.')
  return response.json() as Promise<T>
}

/** Records this visit and returns the previous one. */
export function recordDeploymentsVisit(signal: AbortSignal) {
  return read<{ last_visit: string | null }>(signal, '/v1/hosting/me/visit', 'POST')
}

export function deploymentsOverview(signal: AbortSignal) {
  return read<DeploymentsOverview>(signal, '/v1/hosting/scopes/overview')
}

export function deploymentsNavCounts(signal: AbortSignal) {
  return read<DeploymentsNavCounts>(signal, '/v1/hosting/scopes/nav')
}
