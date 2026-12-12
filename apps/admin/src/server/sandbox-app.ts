import { getApiBaseUrl } from '@/lib/api-url'

export type Release = {
  id: string
  state: 'queued' | 'building' | 'failed' | 'live' | 'retired'
  detail: string
  repo?: string
  ref?: string
  commit?: string
  port: number
  minimum?: number
  rpm?: number
  created_at: string
}
export type AppStatus = {
  url?: string
  published: boolean
  healthy?: boolean
  revision: number
  port?: number
  keep_running: boolean
  health_path?: string
  active_release?: string
  pending_release?: string
  history?: Release[]
  domain?: string
  domain_verified?: boolean
  targets?: { id: string; ready: boolean; wanted: boolean; detail: string }[]
}
export type AppAction =
  | {
      public: true
      port: number
      health_path: string
      keep_running: boolean
      source?: {
        repo?: string
        ref?: string
        build: string
        start: string
        pool?: string[]
        minimum?: number
        rpm?: number
      }
    }
  | { domain: string }
  | { rollback: string; port: number; public: true }
  | 'unpublish'

function appUrl(id: string) {
  return (
    getApiBaseUrl() + '/v1/sandbox/instances/' + encodeURIComponent(id) + '/app'
  )
}

export async function sandboxAppsEnabled(
  id: string,
  signal: AbortSignal,
): Promise<boolean> {
  const res = await fetch(appUrl(id) + '?capabilities=1', {
    method: 'GET',
    credentials: 'include',
    cache: 'no-store',
    signal,
  })
  if (!res.ok) return false
  return (await res.json())?.enabled === true
}

export async function sandboxApp(
  id: string,
  action?: AppAction,
  signal?: AbortSignal,
): Promise<AppStatus> {
  const method = action === 'unpublish' ? 'DELETE' : action ? 'POST' : 'GET'
  const result = await fetch(appUrl(id), {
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
