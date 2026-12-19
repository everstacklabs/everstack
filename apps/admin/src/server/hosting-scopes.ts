import { z } from 'zod'
import { getApiBaseUrl } from '@/lib/api-url'
import { hostingRequest } from './hosting-policy'

// Scoped reads: /v1/hosting/scopes/{resolve,logs,activity,metrics,usage}.
// Every fetcher here takes a branded NarrowScope (a project, an environment
// or one thing in it), never an instance-wide read. The gateway resolves
// slugs and ids itself and echoes the scope it resolved; a response whose
// echo differs from the one the page resolved is refused, never rendered.
// This module imports no instance fetcher (a vitest scans it).

declare const narrowBrand: unique symbol

/** A scope narrower than the instance, named from the URL path only. */
export type NarrowScope = {
  readonly project: string
  readonly env?: string
  readonly kind?: string
  readonly id?: string
  readonly [narrowBrand]: true
}

const printable = (value: string) => value.length > 0 && value.length <= 255 && !/\p{Cc}/u.test(value)

/** Builds a NarrowScope, or undefined when the path cannot name one. */
export function narrowScope(ref: { project?: string; env?: string; kind?: string; id?: string }): NarrowScope | undefined {
  const { project, env, kind, id } = ref
  if (!project || !printable(project)) return undefined
  if (env !== undefined && !printable(env)) return undefined
  const resource = kind !== undefined || id !== undefined
  if (resource && (!env || !kind || !id || !printable(kind) || !printable(id))) return undefined
  const out: Record<string, string> = { project }
  if (env) out.env = env
  if (resource) Object.assign(out, { kind, id })
  return out as unknown as NarrowScope
}

export type ScopeLevel = 'project' | 'environment' | 'resource'

const echo = z.object({
  level: z.enum(['project', 'environment', 'resource']),
  project_id: z.string(),
  environment_id: z.string().optional(),
  kind: z.string().optional(),
  resource_id: z.string().optional(),
})
export type ScopeEcho = z.infer<typeof echo>

const named = z.object({ id: z.string(), slug: z.string(), name: z.string(), kind: z.string().optional() })

const resolved = z.object({
  scope: echo,
  project: named,
  environment: named.optional(),
  resource: z.object({ kind: z.string(), id: z.string(), component_id: z.string(), slug: z.string(), name: z.string() }).optional(),
  crumbs: z.array(z.object({ label: z.string(), path: z.string() })),
  path: z.string(),
  can: z.object({ read: z.boolean(), write: z.boolean(), production: z.boolean(), delete: z.boolean() }),
})
export type ResolvedScope = z.infer<typeof resolved>

/** The gateway predates scoped reads: the console says so and never retries an instance read. */
export class NewerGatewayError extends Error {
  constructor() {
    super('This page needs a newer gateway.')
  }
}

/** One answer for a foreign, missing, deleted or unreadable scope. */
export class ScopeNotFoundError extends Error {
  constructor() {
    super('Not found')
  }
}

/** The response is for another scope than the page resolved. */
export class ScopeMismatchError extends Error {
  constructor() {
    super('The answer was for another scope.')
  }
}

export class ScopeReadError extends Error {
  /**
   * `retryAfter` is how long a busy gateway asked to be left alone, in ms.
   * `code` says which limit a 429 hit; an older gateway sends none.
   */
  constructor(readonly status: number, readonly retryAfter?: number, readonly code?: string) {
    super(status === 403 ? 'You can’t read this here.' : 'Couldn’t load this.')
  }
}

function sameEcho(a: ScopeEcho, b: ScopeEcho) {
  return a.level === b.level && a.project_id === b.project_id && (a.environment_id ?? '') === (b.environment_id ?? '') &&
    (a.kind ?? '') === (b.kind ?? '') && (a.resource_id ?? '') === (b.resource_id ?? '')
}

function levelOf(scope: NarrowScope): ScopeLevel {
  return scope.id ? 'resource' : scope.env ? 'environment' : 'project'
}

async function failure(response: Response): Promise<Error> {
  if (response.status === 404) {
    // A resolver 404 is JSON with one fixed body. An old gateway has no
    // template here, so the router's own plain 404 answers instead.
    const body: unknown = await response.json().catch(() => undefined)
    return body && typeof body === 'object' && 'error' in body ? new ScopeNotFoundError() : new NewerGatewayError()
  }
  const seconds = Number(response.headers.get('Retry-After'))
  const body: unknown = response.status === 429 ? await response.json().catch(() => undefined) : undefined
  const code = body && typeof body === 'object' && 'code' in body && typeof body.code === 'string' ? body.code : undefined
  return new ScopeReadError(response.status, seconds > 0 ? Math.min(seconds, 60) * 1000 : undefined, code)
}

async function send(signal: AbortSignal, path: string, init: { method: 'GET' } | { method: 'POST'; body: unknown }) {
  const request = hostingRequest(signal, 10_000)
  const headers = init.method === 'POST' ? { ...request.headers, 'Content-Type': 'application/json' } : request.headers
  const response = await fetch(getApiBaseUrl() + path, {
    ...request,
    headers,
    method: init.method,
    ...(init.method === 'POST' ? { body: JSON.stringify(init.body) } : {}),
  })
  if (!response.ok) throw await failure(response)
  const body: unknown = await response.json().catch(() => null)
  request.signal.throwIfAborted()
  return body
}

function body(scope: NarrowScope) {
  const out: Record<string, string> = { project: scope.project }
  if (scope.env) out.env = scope.env
  if (scope.kind && scope.id) Object.assign(out, { kind: scope.kind, id: scope.id })
  return out
}

/** Resolves the scope the URL names. Its echo is what every later read must repeat. */
export async function resolveScope(signal: AbortSignal, scope: NarrowScope): Promise<ResolvedScope> {
  const query = new URLSearchParams(body(scope)).toString()
  const data = resolved.parse(await send(signal, '/v1/hosting/scopes/resolve?' + query, { method: 'GET' }))
  if (data.scope.level !== levelOf(scope)) throw new ScopeMismatchError()
  return data
}

function checked<S extends z.ZodType<{ scope: ScopeEcho }, z.ZodTypeDef, unknown>>(schema: S, raw: unknown, expect: ScopeEcho): z.output<S> {
  const data: z.output<S> = schema.parse(raw)
  if (!sameEcho(data.scope, expect)) throw new ScopeMismatchError()
  return data
}

// Logs -----------------------------------------------------------------------

const line = z.object({
  id: z.string(),
  ts: z.string(),
  sandbox_id: z.string(),
  source: z.string(),
  stream: z.string(),
  level: z.string(),
  line: z.string(),
  kind: z.string().optional(),
  resource_id: z.string().optional(),
})
export type ScopeLine = z.infer<typeof line>

const logsPage = z.object({
  scope: echo,
  rows: z.array(line).nullable().transform((rows) => rows ?? []),
  before: z.string().optional(),
  retention_days: z.number(),
  about: z.boolean(),
})
export type ScopeLogsPage = z.infer<typeof logsPage>

export type LogsQuery = { before?: string; search?: string; errors_only?: boolean; from?: string; to?: string }

export async function scopeLogs(signal: AbortSignal, scope: NarrowScope, expect: ScopeEcho, query: LogsQuery = {}) {
  const raw = await send(signal, '/v1/hosting/scopes/logs/list', { method: 'POST', body: { ...body(scope), ...query } })
  return checked(logsPage, raw, expect)
}

const counts = z.object({
  scope: echo,
  counts: z.array(z.object({ level: z.string(), count: z.number().nullable(), about: z.boolean() })),
})
export type ScopeLogCounts = z.infer<typeof counts>

/** The count trail: the instance total and each narrower level down to this scope. */
export async function scopeLogCounts(signal: AbortSignal, scope: NarrowScope, expect: ScopeEcho, query: Pick<LogsQuery, 'from' | 'to'> = {}) {
  const raw = await send(signal, '/v1/hosting/scopes/logs/count', { method: 'POST', body: { ...body(scope), ...query } })
  return checked(counts, raw, expect)
}

export type LogStreamEnd = 'gap' | 'scope_changed' | 'access_lost' | 'unavailable' | 'closed'

// The gateway sends a heartbeat every 15 s; three missed ones is a dead stream.
const STREAM_SILENCE = 45_000

/**
 * Follows new lines at a scope until the stream ends, and says why it did.
 * The request names the scope by the ids the page resolved, never by slug:
 * a stream has no echo to check, so a renamed or reused slug must not be
 * able to move it. Lines are handed over in whole batches. The gateway's
 * resume token is not kept: it covers the caller's access, not which
 * machines are in the scope, so every stream opens anew.
 */
export async function scopeLogStream(signal: AbortSignal, expect: ScopeEcho, query: Pick<LogsQuery, 'search' | 'errors_only'>,
  onBatch: (lines: ScopeLine[]) => void): Promise<LogStreamEnd> {
  const stop = new AbortController()
  const abort = () => stop.abort()
  signal.addEventListener('abort', abort, { once: true })
  if (signal.aborted) abort()
  let timer = setTimeout(abort, STREAM_SILENCE)
  try {
    const request = hostingRequest(stop.signal)
    const response = await fetch(getApiBaseUrl() + '/v1/hosting/scopes/logs/stream', {
      ...request,
      // Open for as long as the page is: only silence or the page ends it.
      signal: stop.signal,
      method: 'POST',
      headers: { ...request.headers, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        project: expect.project_id,
        ...(expect.environment_id ? { env: expect.environment_id } : {}),
        ...(expect.kind && expect.resource_id ? { kind: expect.kind, id: expect.resource_id } : {}),
        ...query,
      }),
    })
    if (!response.ok) throw await failure(response)
    if (!response.body) return 'closed'
    const reader = response.body.getReader()
    const decoder = new TextDecoder()
    let buffer = ''
    let lines: ScopeLine[] = []
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return 'closed'
      clearTimeout(timer)
      timer = setTimeout(abort, STREAM_SILENCE)
      buffer += decoder.decode(value, { stream: true })
      const events = buffer.split('\n\n')
      buffer = events.pop() ?? ''
      for (const text of events) {
        const name = /^event: (.*)$/m.exec(text)?.[1]
        const data = /^data: (.*)$/m.exec(text)?.[1]
        if (!name || !data) continue // a heartbeat comment
        const raw: unknown = JSON.parse(data)
        if (name === 'line') lines.push(line.parse(raw))
        else if (name === 'checkpoint') {
          onBatch(lines)
          lines = []
        } else if (name === 'gap') return 'gap'
        else if (name === 'end') {
          return z.object({ reason: z.enum(['scope_changed', 'access_lost', 'unavailable']).catch('unavailable') }).parse(raw).reason
        }
      }
    }
  } finally {
    clearTimeout(timer)
    signal.removeEventListener('abort', abort)
    abort()
  }
}

// Activity -------------------------------------------------------------------

const activity = z.object({
  id: z.string(),
  occurred_at: z.string(),
  actor_name: z.string(),
  action: z.string(),
  component_id: z.string(),
  component_name: z.string(),
  resource_kind: z.string(),
  sandbox_id: z.string().optional(),
  service_id: z.string().optional(),
  release_id: z.string().optional(),
  variable_name: z.string().optional(),
  branch: z.string().optional(),
  sha: z.string().optional(),
  reason: z.string().optional(),
  attempt: z.number().optional(),
})
export type ScopeActivity = z.infer<typeof activity>

const activityPage = z.object({
  scope: echo,
  rows: z.array(activity).nullable().transform((rows) => rows ?? []),
  before: z.string().optional(),
})

export async function scopeActivity(signal: AbortSignal, scope: NarrowScope, expect: ScopeEcho, before?: string) {
  const raw = await send(signal, '/v1/hosting/scopes/activity/list', { method: 'POST', body: { ...body(scope), ...(before ? { before } : {}) } })
  return checked(activityPage, raw, expect)
}

// Metrics --------------------------------------------------------------------

const point = z.object({ bucket: z.string(), value: z.number() })
const metrics = z.object({
  scope: echo,
  range: z.enum(['24h', '7d']),
  from: z.string(),
  to: z.string(),
  series: z.array(z.object({ kind: z.string(), resource_id: z.string(), metric: z.string(), points: z.array(point).nullable().transform((p) => p ?? []) }))
    .nullable().transform((s) => s ?? []),
  releases: z.array(z.object({ kind: z.string(), resource_id: z.string(), release_id: z.string(), at: z.string() }))
    .nullable().transform((r) => r ?? []),
  machines: z.array(z.object({
    kind: z.string(), resource_id: z.string(), sandbox_id: z.string(), cpu_percent: z.number(),
    memory_usage: z.number(), memory_limit: z.number(), at: z.string(),
  })).nullable().transform((m) => m ?? []),
  truncated: z.boolean().optional(),
})
export type ScopeMetrics = z.infer<typeof metrics>
export type MetricsRange = '24h' | '7d'

/** Metrics, with a number for each copy that it keeps while this page has the reading. */
export type NumberedMetrics = ScopeMetrics & { copies: Record<string, number> }

export async function scopeMetrics(signal: AbortSignal, scope: NarrowScope, expect: ScopeEcho, range: MetricsRange = '24h') {
  const raw = await send(signal, '/v1/hosting/scopes/metrics/series', { method: 'POST', body: { ...body(scope), ...(range === '24h' ? {} : { range }) } })
  return checked(metrics, raw, expect)
}

// Usage ----------------------------------------------------------------------

const usageLine = z.object({
  metric: z.string(),
  quantity: z.string().nullable(),
  quality: z.enum(['measured', 'estimated', 'partial', 'unavailable']),
  unit: z.string(),
  estimate_micros: z.string().nullable(),
})
const usage = z.object({
  scope: echo,
  available: z.boolean(),
  /** This caller may see every machine's usage. Not said by an older gateway: taken as no. */
  full_view: z.boolean().optional().transform((full) => full ?? false),
  usage: z.object({
    month: z.string(),
    /** Why a reading or a price is missing. */
    gaps: z.array(z.string()).nullish().transform((codes) => codes ?? []),
    totals: z.object({
      metrics: z.array(usageLine),
      sandbox_charge_micros: z.string().nullable(),
      sandbox_quality: z.enum(['measured', 'estimated', 'partial', 'unavailable']),
      estimate_micros: z.string().nullable(),
      estimate_quality: z.enum(['measured', 'estimated', 'partial', 'unavailable']),
    }),
  }).passthrough().nullable().optional(),
})
export type ScopeUsage = z.infer<typeof usage>

export async function scopeUsage(signal: AbortSignal, scope: NarrowScope, expect: ScopeEcho) {
  const raw = await send(signal, '/v1/hosting/scopes/usage/list', { method: 'POST', body: body(scope) })
  return checked(usage, raw, expect)
}
