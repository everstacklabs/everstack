import { activeOrgHeaders } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'

export type DatabaseKind = 'postgres' | 'redis'
export const databaseStates = ['provisioning', 'ready', 'suspending', 'suspended', 'retiring', 'retained', 'purging', 'error', 'storage_error'] as const
export type AppDatabase = {
  id: string
  name: string
  kind: DatabaseKind
  status: (typeof databaseStates)[number]
  linked_apps: string[]
  purge_after?: string
}
export type DatabaseCatalog = {
  services: AppDatabase[]
  limit: number
  storage_gib: number
  can_provision: boolean
  can_delete: boolean
  can_link: boolean
  can_connect?: boolean
  pool_status?: 'full' | 'unavailable'
}
export type DatabaseChange =
  | { action: 'create'; name: string; kind: DatabaseKind; signal?: AbortSignal }
  | { action: 'retire'; id: string; confirm_name: string }
  | { action: 'restore'; id: string }

const base = () => getApiBaseUrl() + '/v1/sandbox/app-services'
const request = { credentials: 'include', cache: 'no-store' } as const
const invalid = () => new Error('Couldn’t load database details. Try again.')

// Only the management fields belong in query state. Keep credentials out
// even if a gateway returns extra fields during a rolling upgrade.
function database(input: unknown): AppDatabase {
  const row = input as Partial<AppDatabase> | null
  if (!row || typeof row.id !== 'string' || typeof row.name !== 'string' ||
    (row.kind !== 'postgres' && row.kind !== 'redis') || !row.status || !databaseStates.includes(row.status) ||
    !Array.isArray(row.linked_apps) || row.linked_apps.some((id) => typeof id !== 'string') ||
    (row.purge_after !== undefined && (typeof row.purge_after !== 'string' || isNaN(Date.parse(row.purge_after))))) throw invalid()
  return {
    id: row.id, name: row.name, kind: row.kind, status: row.status, linked_apps: row.linked_apps,
    ...(row.purge_after ? { purge_after: row.purge_after } : {}),
  }
}

export async function databasesEnabled(signal: AbortSignal, strict = true): Promise<boolean> {
  const response = await fetch(base() + '?capabilities=1', { ...request, headers: activeOrgHeaders(), signal })
  if (response.status === 403 || response.status === 404) return false
  const data = response.ok ? await response.json().catch(() => null) : null
  if (!strict) return data?.enabled === true
  if (typeof data?.enabled !== 'boolean') throw invalid()
  return data.enabled
}

export async function listDatabases(signal: AbortSignal): Promise<DatabaseCatalog> {
  const response = await fetch(base(), { ...request, headers: activeOrgHeaders(), signal })
  if (response.status === 403 || response.status === 404) throw new Error('Databases are unavailable in this instance.')
  const data = response.ok ? await response.json().catch(() => null) : null
  if (!Array.isArray(data?.services) || !Number.isInteger(data.limit) || !Number.isInteger(data.storage_gib)) throw invalid()
  return {
    services: data.services.map(database),
    limit: data.limit,
    storage_gib: data.storage_gib,
    can_provision: data.can_provision === true,
    can_delete: data.can_delete === true,
    can_link: data.can_link === true,
    can_connect: data.can_connect === true,
    ...(data.pool_status === 'full' || data.pool_status === 'unavailable' ? { pool_status: data.pool_status } : {}),
  }
}

// A definite rejection is safe to distinguish from a lost create response.
export class DatabaseRejected extends Error {
  constructor(message: string, readonly status: number) {
    super(message)
  }
}

export async function changeDatabase(change: DatabaseChange): Promise<AppDatabase | undefined> {
  const suffix = change.action === 'create' ? '' : '/' + encodeURIComponent(change.id) + (change.action === 'restore' ? '/restore' : '')
  const body = change.action === 'create' ? { kind: change.kind, name: change.name }
    : change.action === 'retire' ? { confirm_name: change.confirm_name } : undefined
  const response = await fetch(base() + suffix, {
    ...request, signal: change.action === 'create' ? change.signal : undefined, method: change.action === 'retire' ? 'DELETE' : 'POST',
    headers: { ...activeOrgHeaders(), ...(body && { 'Content-Type': 'application/json' }) },
    body: body && JSON.stringify(body),
  })
  if (response.status === 403) throw new DatabaseRejected('You don’t have permission to manage databases.', response.status)
  if (response.status === 507 && change.action === 'create') throw new DatabaseRejected('This region has no free database slots. Try again later.', response.status)
  if (response.status === 409) {
    if (change.action === 'retire') throw new Error('Detach this database from every saved and live deployment first.')
    if (change.action === 'restore') throw new Error('This database can no longer be restored.')
    throw new DatabaseRejected('Check the name and available capacity, including databases awaiting deletion.', response.status)
  }
  if (!response.ok) throw new Error('Couldn’t save the database change. Try again.')
  return change.action === 'create' ? database(await response.json().catch(() => null)) : undefined
}

export async function detachDatabase(id: string, version: string, name: string): Promise<void> {
  const response = await fetch(getApiBaseUrl() + '/v1/sandbox/instances/' + encodeURIComponent(id) + '/app/variables/detach', {
    ...request, method: 'POST', headers: { ...activeOrgHeaders(), 'Content-Type': 'application/json' },
    body: JSON.stringify({ version, remove: [name] }),
  })
  if (response.status === 409) throw new Error('The deployment or its variables changed. Reload and try again.')
  if (!response.ok) throw new Error('Couldn’t detach this database. Try again.')
}

export type DatabaseInspection =
  | { action: 'tables' }
  | { action: 'rows'; schema: string; table: string }
  | { action: 'keys'; cursor?: string }
  | { action: 'value'; key: string }

export type DatabaseSample = {
  columns: string[]
  rows: (string | null)[][]
  next_cursor?: string
  truncated: boolean
}

// Inspection results may contain customer data. Keep both the selection
// and the response in the mounted inspector, never in React Query or URLs.
export async function inspectDatabase(id: string, selection: DatabaseInspection, signal: AbortSignal): Promise<DatabaseSample> {
  const response = await fetch(base() + '/' + encodeURIComponent(id) + '/inspect', {
    ...request, method: 'POST', redirect: 'error', signal,
    headers: { ...activeOrgHeaders(), 'Content-Type': 'application/json' },
    body: JSON.stringify(selection),
  })
  const result = response.ok ? await response.json().catch(() => null) : null
  if (!Array.isArray(result?.columns) || result.columns.some((col: unknown) => typeof col !== 'string') ||
      !Array.isArray(result.rows) || result.rows.some((row: unknown) => !Array.isArray(row) ||
        row.length !== result.columns.length || row.some((cell) => cell !== null && typeof cell !== 'string')) ||
      (result.next_cursor !== undefined && typeof result.next_cursor !== 'string')) throw invalid()
  const { columns, rows, next_cursor } = result
  if ((selection.action === 'keys' || selection.action === 'tables') &&
      (columns.length !== 2 || rows.some((row: (string | null)[]) => !row[0] || !row[1]))) throw invalid()
  return { columns, rows, next_cursor, truncated: result.truncated === true }
}

export async function probeDatabase(id: string, signal: AbortSignal): Promise<void> {
  const response = await fetch(base() + '/' + encodeURIComponent(id) + '/probe', {
    ...request, method: 'POST', headers: activeOrgHeaders(), redirect: 'error', signal,
  })
  if (!response.ok || (await response.json().catch(() => null))?.ok !== true) throw invalid()
}
