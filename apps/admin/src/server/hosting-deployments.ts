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
    /** The environment's id, sent only where the scoped pages are on. */
    environment_id?: string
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

/** The page's time range: every card's request count covers it. */
export type DeploymentsRange = '6h' | '24h' | '7d'

export const DEFAULT_RANGE: DeploymentsRange = '24h'

export type DeploymentsOverview = {
  now: string
  last_visit?: string | null
  since: string
  /** The range the gateway counted; an older gateway leaves it out (24h). */
  window?: DeploymentsRange
  cards: DeploymentCard[]
  truncated?: boolean
}

export type DeploymentsNavItem = { count: number; needs_you?: number }

export type DeploymentsNavCounts = {
  items: Partial<Record<'projects' | 'sandboxes' | 'functions' | 'sites' | 'storage', DeploymentsNavItem>>
  needs_you?: number
}

/**
 * The browser is signed in as someone else than the page was drawn for:
 * another tab changed the session. Nothing was read for, or written to, them.
 */
export class OtherPersonError extends Error {
  constructor() { super('You are signed in as someone else now.') }
}

/** Says who a request is for, as the session names them; the gateway refuses it for anyone else. */
const meantFor = (person: string) => ({ 'X-Everstack-For': person })

async function read<T>(signal: AbortSignal, path: string, person?: string, method: 'GET' | 'POST' = 'GET'): Promise<T> {
  const request = hostingRequest(signal)
  const headers = {
    ...request.headers, ...(person !== undefined && meantFor(person)),
    // A POST is a cookie write: the gateway's cross-site guard wants JSON.
    ...(method === 'POST' && { 'Content-Type': 'application/json' }),
  }
  const response = await fetch(getApiBaseUrl() + path, { ...request, headers, method })
  if (person !== undefined && response.status === 409) throw new OtherPersonError()
  if (!response.ok) throw new Error(response.status === 404 ? 'Deployments is not available here.' : 'Couldn’t load Deployments.')
  return response.json() as Promise<T>
}

/** Records this visit of the person the page shows and returns the previous one. */
export function recordDeploymentsVisit(signal: AbortSignal, person: string) {
  return read<{ last_visit: string | null }>(signal, '/v1/hosting/me/visit', person, 'POST')
}

export function deploymentsOverview(signal: AbortSignal, range: DeploymentsRange = DEFAULT_RANGE) {
  // The default goes without a query, as every gateway accepts it.
  const query = range === DEFAULT_RANGE ? '' : `?window=${range}`
  return read<DeploymentsOverview>(signal, '/v1/hosting/scopes/overview' + query)
}

export function deploymentsNavCounts(signal: AbortSignal) {
  return read<DeploymentsNavCounts>(signal, '/v1/hosting/scopes/nav')
}

export type PlaceRefKind = DeploymentKind | 'project'

/** One of the person's Pinned or Recent, named with their own access today. */
export type ServerPlace = {
  kind: PlaceRefKind
  id: string
  name: string
  /** A project's own, or the one a placed thing is in where its new page is on: for the link. */
  project?: { id: string; slug: string; name: string }
  environment_id?: string
  /** The new page's address, on a row this console added before the gateway named it. */
  page?: string
  mark?: { kind: DeploymentKind; image?: string; framework?: string }
}

export type ServerPlaces = {
  pins: ServerPlace[]
  recents: ServerPlace[]
  /** Kinds the gateway could not check: theirs are left out, not gone. */
  unchecked?: PlaceRefKind[]
}

/**
 * The lists of the person named. The gateway refuses when it is signed in as
 * anyone else, and repeats the name it checked: an answer without it comes
 * from a gateway that did not look, and is dropped.
 */
export async function deploymentsPlaces(signal: AbortSignal, person: string): Promise<ServerPlaces> {
  const { person: whose, ...lists } = await read<ServerPlaces & { person?: unknown }>(signal, '/v1/hosting/scopes/places', person)
  if (!person || whose !== person) throw new OtherPersonError()
  return lists
}

/** "older" hands over a recent this browser kept: it goes under the others. */
export type PlaceWrite = 'pin' | 'unpin' | 'recent' | 'older'

/**
 * Whether the places handler itself gave this answer. A gateway without the
 * feature answers 404 too, from its router, and says nothing about the thing.
 */
async function said(response: Response, error: string) {
  if (!response.headers.get('Cache-Control')?.includes('no-store')) return false
  const body: unknown = await response.json().catch(() => null)
  return (body as { error?: unknown } | null)?.error === error
}

/**
 * Pins, unpins or opens one thing. "gone" is the handler's one answer for a
 * thing that is missing or not readable; "full" refuses a pin past the cap.
 * Anything else throws, so a caller can keep what it has and try later: an
 * OtherPersonError when the browser is signed in as someone else than person.
 */
export async function writePlace(signal: AbortSignal, write: PlaceWrite, kind: PlaceRefKind, id: string, person: string): Promise<'ok' | 'gone' | 'full'> {
  const request = hostingRequest(signal)
  const path = `/v1/hosting/scopes/places/${write === 'recent' || write === 'older' ? 'recents' : 'pins'}/${encodeURIComponent(kind)}/${encodeURIComponent(id)}`
  const method = write === 'unpin' ? 'DELETE' : write === 'recent' ? 'POST' : 'PUT'
  // A cookie write: the gateway's cross-site guard wants JSON.
  const response = await fetch(getApiBaseUrl() + path, { ...request, headers: { ...request.headers, ...meantFor(person), 'Content-Type': 'application/json' }, method })
  if (response.ok) return 'ok'
  if (response.status === 404 && await said(response, 'resource not found')) return 'gone'
  if (response.status === 409) {
    if (await said(response.clone(), 'pins are full')) return 'full'
    if (await said(response, 'signed in as another person')) throw new OtherPersonError()
  }
  throw new Error('Couldn’t save Pinned and Recent.')
}
