import { z } from 'zod'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { hostingRequest } from './hosting-policy'
import { utcMonth } from './hosting-prices'

const id = z.string().regex(/^[a-z0-9_][a-z0-9_.:-]{0,254}$/i)
const month = z.string().regex(/^(?!0000)[0-9]{4}-(0[1-9]|1[0-2])$/)
const timestamp = z.string().datetime()
const integer = z.string().regex(/^(0|-?[1-9][0-9]{0,37})$/)
const digest = z.string().regex(/^[a-f0-9]{64}$/)
const cursor = z.string().min(1).max(1024).regex(/^[^\p{Cc}]+$/u)
const quality = z.enum(['measured', 'estimated', 'partial', 'unavailable'])
const kind = z.enum(['sandbox', 'app', 'worker'])
const name = z.string().min(1).max(512).nullable()

const filters = z.object({
  month: month.refine((value) => value <= utcMonth()).optional(),
  environment_id: id.optional(),
  component_id: id.optional(),
})

export type UsageFilters = z.infer<typeof filters>

// Do not silently broaden a malformed, filtered link to the whole project.
export function usageSearch(search: Record<string, unknown>): UsageFilters & { invalid?: true } {
  const result = filters.safeParse(search)
  return result.success ? result.data : { invalid: true }
}

const pricing = z.object({
  version: z.number().int().safe().positive(), sha256: digest,
  currency: z.literal('USD'), tentative: z.literal(true), basis: z.literal('sandbox'),
})
const allowance = z.discriminatedUnion('scope', [
  z.object({
    scope: z.literal('org'), metric: z.enum(['sandbox.cpu', 'sandbox.memory']),
    unit: z.enum(['vcpu_second', 'gib_second']), quantity: integer.nullable(), unlimited: z.boolean(),
    period_start: timestamp, period_end: timestamp, changed_during_period: z.boolean(),
  }),
  z.object({
    scope: z.literal('instance'), metric: z.literal('storage'), unit: z.literal('byte'),
    quantity: integer, unlimited: z.literal(false), period_start: z.null(), period_end: z.null(),
    changed_during_period: z.literal(false),
  }),
])

const units = {
  compute: 'copy_second',
  'compute.cpu': 'millicpu_second',
  'compute.memory': 'mib_second',
  'compute.sandbox_charge': 'micros',
  'copies.current': 'count',
  'copies.peak': 'count',
  build: 'millisecond',
  'network.rx': 'byte',
  'network.tx': 'byte',
  'network.coverage': 'millisecond',
} as const
const line = z.object({
  metric: z.enum(Object.keys(units) as [keyof typeof units, ...(keyof typeof units)[]]),
  dimension: z.string().max(128),
  unit: z.enum(['copy_second', 'millicpu_second', 'mib_second', 'micros', 'count', 'millisecond', 'byte']),
  quantity: integer.nullable(), quality, usage_month: month,
  estimate_micros: integer.nullable(), pricing: pricing.nullable(),
})
const service = z.object({ environment_id: id, component_id: id, kind })
const row = line.merge(service)
const totals = z.object({
  metrics: z.array(line),
  sandbox_charge_micros: integer.nullable(), sandbox_quality: quality,
  estimate_micros: integer.nullable(), estimate_quality: quality,
})
const summary = z.object({ project_id: id, totals, gaps: z.array(z.string()) })
const snapshot = z.object({
  month, started_at: timestamp.nullable(), as_of: timestamp.nullable(), closed: z.boolean(),
  revision: digest, pricing: pricing.nullable(), allowances: z.array(allowance),
})
const home = snapshot.extend({ projects: z.array(summary), projects_truncated: z.boolean() })
const report = snapshot.merge(summary).extend({
  months: z.array(month), environments: z.array(z.object({ environment_id: id, name })),
  components: z.array(service.extend({ name })), rows: z.array(row).max(100), next: cursor.nullable(),
})

export type UsageLine = z.infer<typeof line>
export type UsageRow = z.infer<typeof row>
export type UsageSummary = z.infer<typeof summary>
export type UsageSnapshot = z.infer<typeof snapshot>
export type UsageHome = z.infer<typeof home>
export type ProjectUsage = z.infer<typeof report>
export type UsageScope = { base: string; org: string | null; currentMonth: string; prices: boolean }
export type UsagePage = { after: string; revision: string }

export class UsageError extends Error {
  constructor(readonly status: number) {
    super('Couldn’t load usage.')
  }
}

async function read(scope: UsageScope, path: string, signal: AbortSignal) {
  function check() {
    signal.throwIfAborted()
    if (scope.base !== getApiBaseUrl() || scope.org !== getActiveOrgId() || scope.currentMonth !== utcMonth()) {
      throw new UsageError(403)
    }
  }
  check()
  const options = hostingRequest(signal, 5_000)
  const response = await fetch(scope.base + '/v1/hosting/' + path, { ...options, method: 'GET' })
  if (response.status !== 200) throw new UsageError(response.status)
  const body: unknown = await response.json().catch(() => null)
  options.signal.throwIfAborted()
  check()
  return body
}

// Keep physical readings when prices are disabled. In particular the existing
// sandbox charge is itself a metric, not just a field on the summary.
function checkSnapshot(data: UsageSnapshot, scope: UsageScope, requestedMonth = scope.currentMonth) {
  if (data.month !== requestedMonth || (data.started_at && data.as_of && Date.parse(data.started_at) > Date.parse(data.as_of))) {
    throw new UsageError(0)
  }
  if (!scope.prices) data.pricing = null
  data.allowances = data.allowances.filter((item) => {
    if (data.month !== scope.currentMonth || item.quantity?.startsWith('-')) return false
    if (item.scope === 'instance') return true
    return (item.unlimited || item.quantity !== null) && Date.parse(item.period_start) < Date.parse(item.period_end)
      && item.unit === (item.metric === 'sandbox.cpu' ? 'vcpu_second' : 'gib_second')
  })
}

function visibleLines<T extends UsageLine>(lines: T[], data: UsageSnapshot) {
  return lines.filter((item) => {
    if (item.unit !== units[item.metric] || item.usage_month > data.month) throw new UsageError(0)
    if (!data.pricing) {
      item.pricing = null
      item.estimate_micros = null
      return item.metric !== 'compute.sandbox_charge'
    }
    if ((item.metric === 'compute.sandbox_charge' && !item.pricing)
      || (item.pricing && item.usage_month === data.month &&
        (item.pricing.version !== data.pricing.version || item.pricing.sha256 !== data.pricing.sha256))
      || (item.estimate_micros !== null && (!item.pricing || !['compute', 'build'].includes(item.metric)))) {
      throw new UsageError(0)
    }
    return true
  })
}

function checkTotals({ totals }: UsageSummary, data: UsageSnapshot) {
  totals.metrics = visibleLines(totals.metrics, data)
  if (!data.pricing) {
    totals.sandbox_charge_micros = totals.estimate_micros = null
    totals.sandbox_quality = totals.estimate_quality = 'unavailable'
  }
}

export async function readUsageHome(scope: UsageScope, signal: AbortSignal): Promise<UsageHome> {
  const result = home.safeParse(await read(scope, 'usage', signal))
  if (!result.success) throw new UsageError(0)
  const data = result.data
  checkSnapshot(data, scope)
  if (new Set(data.projects.map((item) => item.project_id)).size !== data.projects.length) throw new UsageError(0)
  for (const project of data.projects) checkTotals(project, data)
  return data
}

export async function readProjectUsage(scope: UsageScope, projectId: string, search: UsageFilters, signal: AbortSignal,
  page?: UsagePage | 'summary'): Promise<ProjectUsage> {
  const parsed = filters.strict().safeParse(search)
  if (!parsed.success || !id.safeParse(projectId).success) throw new UsageError(400)
  const { month, environment_id, component_id } = parsed.data
  const params = new URLSearchParams()
  if (month) params.set('month', month)
  if (environment_id) params.set('environment_id', environment_id)
  if (component_id) params.set('component_id', component_id)
  if (page === 'summary') params.set('rows', 'none')
  else if (page) {
    if (!cursor.safeParse(page.after).success) throw new UsageError(400)
    params.set('after', page.after)
  }
  const path = 'projects/' + encodeURIComponent(projectId) + '/usage' + (params.size ? '?' + params : '')
  const result = report.safeParse(await read(scope, path, signal))
  if (!result.success) throw new UsageError(0)
  const data = result.data
  checkSnapshot(data, scope, month)
  if (page === 'summary' && (data.rows.length || data.next)) throw new UsageError(0)
  if (page && page !== 'summary' && (page.revision !== data.revision || page.after === data.next)) throw new UsageError(409)

  // Filter choices cover the whole month. Detail rows must belong to one
  // of those choices as well as to the requested environment and service.
  const environments = new Set(data.environments.map((item) => item.environment_id))
  const services = new Map(data.components.map((item) => [item.environment_id + '/' + item.component_id, item.kind]))
  if (data.project_id !== projectId || (environment_id && !environments.has(environment_id))
    || environments.size !== data.environments.length || services.size !== data.components.length
    || data.components.some((item) => !environments.has(item.environment_id))
    || (component_id && !data.components.some((item) => item.component_id === component_id
      && (!environment_id || item.environment_id === environment_id)))
    || data.rows.some((item) => (environment_id && item.environment_id !== environment_id)
      || (component_id && item.component_id !== component_id)
      || services.get(item.environment_id + '/' + item.component_id) !== item.kind)) {
    throw new UsageError(0)
  }
  checkTotals(data, data)
  data.rows = visibleLines(data.rows, data)
  return data
}
