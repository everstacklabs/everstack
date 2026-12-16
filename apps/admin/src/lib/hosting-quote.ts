import { z } from 'zod'

// Keep the current meter and the proposal distinct wherever a quote is shown.
export const hostingQuoteLabels = {
  sandbox: 'Billed today as sandbox usage · before plan allowances and credits',
  tentative: 'Tentative Hosting price · proposed, not charged',
  price_pending: 'Price pending',
  varies_with_use: 'Varies with use',
  unavailable: 'Sandbox rate unavailable',
} as const

const decimal = z.string().regex(/^(0|[1-9][0-9]{0,37})$/)
const positive = z.number().int().safe().positive()
const month = z.string().regex(/^[0-9]{4}-(0[1-9]|1[0-2])$/)
const id = z.string().regex(/^[a-z][a-z0-9_-]{0,63}$/)
const machine = z.object({
  class: z.literal('linux-cpu'), cpu_millis: positive, memory_mib: positive,
}).strict()
const selector = z.union([
  machine,
  z.object({ class: z.literal('linux-cpu') }).strict(),
  z.object({ engine: z.enum(['postgres', 'redis']), size_id: id }).strict(),
  z.object({ metric: z.string().min(1) }).strict(),
])
const rate = z.object({
  key: z.string().min(1),
  selector,
  unit: z.enum(['copy_month', 'vcpu_month', 'ram_gb_month', 'service_month', 'gb_month',
    'gb', 'minute', 'preview_month', 'domain_month']),
  mode: z.enum(['priced', 'formula', 'included', 'pending']),
  unit_micros: decimal.nullable(),
  full_month_micros: decimal.nullable(),
  formula: z.object({ cpu: z.literal('compute.vcpu'), ram: z.literal('compute.ram') }).strict().optional(),
  label: z.enum(['Free within limits', 'Estimated at metered rates', 'Included in compute']).optional(),
  bundle_bytes: decimal.optional(),
  basis: z.literal('sandbox').optional(),
  sandbox_today: z.object({
    hour_micros: decimal, full_month_micros: decimal, plan_tier: id,
  }).strict().nullable(),
  reason: z.literal('unavailable').optional(),
}).strict()
const allowance = z.object({
  key: id, plan_id: id, metric: z.string(), quantity: decimal, unit: id,
  scope: z.enum(['org', 'project']), period: z.enum(['billing_period', 'calendar_month']),
  pooled_across_instances: z.boolean(), selector: selector.optional(),
  overage_rate_key: z.string().optional(), active: z.literal(true),
}).strict()
const projection = z.object({
  schema_version: z.literal(2), version: positive, sha256: z.string().regex(/^[a-f0-9]{64}$/),
  month, effective_month: month, currency: z.literal('USD'), tentative: z.literal(true),
  show_prices: z.literal(true), basis: z.literal('sandbox'),
  rates: z.array(rate), allowances: z.array(allowance),
}).strict()

type Shape = z.infer<typeof machine>
export type HostingRate = z.infer<typeof rate>
export type HostingPriceBook = z.infer<typeof projection> & {
  byKey: ReadonlyMap<string, HostingRate>
  byShape: ReadonlyMap<string, HostingRate>
}
export type HostingQuoteItem = {
  item_key: string
  rate_key: string
  count: number
  existing?: boolean
  // Only use a trusted catalog or machine shape. Disk is deliberately excluded.
  verified_shape?: { class: string; cpu_millis: number; memory_mib: number }
}
export type HostingQuoteLine = {
  item_key: string
  rate_key: string
  count: number
  tentative_full_month_micros?: string
  sandbox_today_full_month_micros?: string
  reason?: 'price_pending' | 'varies_with_use'
  sandbox_reason?: 'unavailable'
}
export type HostingQuote = {
  price_version: number
  price_sha256: string
  currency: 'USD'
  tentative: true
  basis: 'sandbox'
  tentative_full_month_micros?: string
  sandbox_today_full_month_micros?: string
  lines: HostingQuoteLine[]
  unpriced: string[]
}

// Same exact denominator as Go. One vCPU = 1000 millicores, one nominal
// GB of compute RAM = 1024 MiB. Round only after adding all resources.
const scale = 128000n
const rounded = (units: bigint) => (units + scale / 2n) / scale
const shapeKey = (s: Shape) => s.cpu_millis + '/' + s.memory_mib
function formulaUnits(byKey: ReadonlyMap<string, HostingRate>, shape: Shape) {
  const cpu = byKey.get('compute.vcpu')?.unit_micros
  const ram = byKey.get('compute.ram')?.unit_micros
  if (!cpu || !ram) return null
  return BigInt(cpu) * BigInt(shape.cpu_millis) * (scale / 1000n)
    + BigInt(ram) * BigInt(shape.memory_mib) * (scale / 1024n)
}

function validRate(r: HostingRate) {
  if ((r.mode === 'formula') !== !!r.formula) return false
  if (r.mode === 'priced' && (!r.unit_micros || r.unit_micros === '0')) return false
  if (r.mode === 'included' && r.unit_micros !== '0') return false
  if (r.mode === 'formula' && r.unit_micros !== null) return false
  if (r.mode === 'pending' && (r.unit_micros !== null || r.full_month_micros !== null)) return false
  const s = r.selector
  if ((r.unit === 'copy_month') !== (r.basis === 'sandbox')) return false
  if ('cpu_millis' in s) {
    return r.unit === 'copy_month' && r.key.startsWith('compute.') && r.key !== 'compute.formula'
      && (r.mode === 'formula' || r.mode === 'priced') && r.full_month_micros !== null
      && !r.bundle_bytes
      && (r.sandbox_today === null) === (r.reason === 'unavailable')
  }
  if ('class' in s) {
    return r.unit === 'copy_month' && r.key === 'compute.formula'
      && r.mode === 'formula' && r.full_month_micros === null && !r.sandbox_today && r.reason === 'unavailable'
  }
  if (r.sandbox_today || r.reason) return false
  if (r.unit === 'copy_month' || r.formula) return false
  if ('engine' in s) {
    return r.key === 'database.' + s.engine + '.' + s.size_id && r.unit === 'service_month'
      && r.mode === 'priced' && r.unit_micros === r.full_month_micros && !!r.bundle_bytes
      && BigInt(r.bundle_bytes) > 0n && BigInt(r.bundle_bytes) % (1n << 30n) === 0n
  }
  if (s.metric !== r.key || r.bundle_bytes) return false
  if (r.unit === 'service_month' || r.unit === 'domain_month' || r.unit === 'preview_month') {
    if (r.mode !== 'included' || r.full_month_micros !== '0') return false
    if (r.unit === 'service_month') return r.key === 'database.backup'
    if (r.unit === 'preview_month') return r.key === 'preview.compute' && r.label === 'Free within limits'
    return r.key === 'domain.custom' || r.key === 'domain.platform'
  }
  return r.full_month_micros === null
}

// Pass the current UTC YYYY-MM explicitly. Pass null after a failed refresh,
// gate change or identity change. There are no local fallback prices.
export function parseHostingPrices(value: unknown, utcMonth: string): HostingPriceBook | null {
  const result = projection.safeParse(value)
  if (!result.success) return null
  const book = result.data
  if (book.month !== utcMonth || book.effective_month > utcMonth || (book.version === 1 && book.allowances.length)) return null
  const byKey = new Map<string, HostingRate>()
  const byShape = new Map<string, HostingRate>()
  for (const r of book.rates) {
    if (byKey.has(r.key) || !validRate(r)) return null
    byKey.set(r.key, r)
    if ('cpu_millis' in r.selector) {
      const key = shapeKey(r.selector)
      if (byShape.has(key)) return null
      byShape.set(key, r)
    }
  }
  const cpu = byKey.get('compute.vcpu')
  const ram = byKey.get('compute.ram')
  if (cpu?.unit !== 'vcpu_month' || cpu.mode !== 'priced' || ram?.unit !== 'ram_gb_month'
    || ram.mode !== 'priced' || byKey.get('compute.formula')?.mode !== 'formula'
    || byKey.get('compute.formula')?.full_month_micros !== null) return null
  // A partial response must not silently route a missing fixed profile
  // through the (usually more expensive) metered formula.
  for (const key of ['compute.nano', 'compute.small']) {
    const fixed = byKey.get(key)
    if (fixed?.unit !== 'copy_month' || fixed.mode !== 'priced') return null
  }
  for (const r of byShape.values()) {
    if (!('cpu_millis' in r.selector)) return null
    const units = formulaUnits(byKey, r.selector)
    if (units === null) return null
    if (r.mode === 'formula') {
      if (rounded(units).toString() !== r.full_month_micros) return null
    } else if (!r.unit_micros || r.unit_micros !== r.full_month_micros || BigInt(r.unit_micros) * scale > units) {
      return null
    } else {
      for (const other of byShape.values()) {
        if (other.mode === 'priced' && other.unit_micros && 'cpu_millis' in other.selector
          && other.selector.cpu_millis >= r.selector.cpu_millis && other.selector.memory_mib >= r.selector.memory_mib
          && BigInt(other.unit_micros) < BigInt(r.unit_micros)) return null
      }
    }
  }
  return { ...book, byKey, byShape }
}

function resolve(book: HostingPriceBook, item: HostingQuoteItem) {
  const r = book.byKey.get(item.rate_key)
  if (!r) return
  if (!item.verified_shape) return r.key === 'compute.formula' ? undefined : r
  const shape = machine.safeParse(item.verified_shape)
  if (r.unit !== 'copy_month' || !shape.success) return
  const exact = book.byShape.get(shapeKey(shape.data))
  if (r.key === 'compute.formula') return exact ?? r
  return exact === r ? r : undefined
}

function monthlyUnits(book: HostingPriceBook, r: HostingRate, item: HostingQuoteItem) {
  if (r.mode === 'formula') {
    const shape = 'cpu_millis' in r.selector ? r.selector : machine.safeParse(item.verified_shape).data
    return shape ? formulaUnits(book.byKey, shape) : null
  }
  return r.full_month_micros === null ? null : BigInt(r.full_month_micros) * scale
}

function sameItem(a: HostingQuoteItem, b: HostingQuoteItem) {
  const x = a.verified_shape
  const y = b.verified_shape
  return a.rate_key === b.rate_key && a.count === b.count && !!a.existing === !!b.existing
    && x?.class === y?.class && x?.cpu_millis === y?.cpu_millis && x?.memory_mib === y?.memory_mib
}

// Compare Unicode code points as in Go's UTF-8 string ordering, independent
// of the browser's locale or the order of links.
function compareIDs(a: string, b: string) {
  const left = Array.from(a)
  const right = Array.from(b)
  for (let i = 0; i < Math.min(left.length, right.length); i++) {
    if (left[i] !== right[i]) return left[i].codePointAt(0)! - right[i].codePointAt(0)!
  }
  return left.length - right.length
}

export function quoteHosting(book: HostingPriceBook | null | undefined, items: readonly HostingQuoteItem[]): HostingQuote | null {
  if (!book?.byKey || !book.show_prices || !book.tentative) return null
  const quote: HostingQuote = {
    price_version: book.version, price_sha256: book.sha256, currency: book.currency,
    tentative: true, basis: 'sandbox', lines: [], unpriced: [],
  }
  const seen = new Map<string, HostingQuoteItem>()
  const fractions: { line: HostingQuoteLine; remainder: bigint }[] = []
  let total = 0n
  let sandboxTotal = 0n
  let hasMachines = false
  let sandboxComplete = true
  for (const item of items) {
    if (!item.item_key || !Number.isSafeInteger(item.count) || item.count < 1) return null
    const previous = seen.get(item.item_key)
    if (previous) {
      if (!sameItem(previous, item)) return null
      continue
    }
    seen.set(item.item_key, item)
    if (item.existing) continue
    const r = resolve(book, item)
    const line: HostingQuoteLine = {
      item_key: item.item_key, rate_key: r?.key ?? item.rate_key, count: item.count,
    }
    if (!r || r.mode === 'pending') {
      line.reason = 'price_pending'
    } else {
      const units = monthlyUnits(book, r, item)
      if (units === null) {
        line.reason = 'varies_with_use'
      } else {
        const amount = units * BigInt(item.count)
        total += amount
        line.tentative_full_month_micros = (amount / scale).toString()
        if (amount % scale) fractions.push({ line, remainder: amount % scale })
      }
    }
    if (line.reason) quote.unpriced.push(item.item_key)
    if (item.rate_key.startsWith('compute.') && r?.unit !== 'vcpu_month' && r?.unit !== 'ram_gb_month') {
      hasMachines = true
      if (r?.sandbox_today) {
        const amount = BigInt(r.sandbox_today.full_month_micros) * BigInt(item.count)
        line.sandbox_today_full_month_micros = amount.toString()
        sandboxTotal += amount
      } else {
        line.sandbox_reason = 'unavailable'
        sandboxComplete = false
      }
    }
    quote.lines.push(line)
  }
  fractions.sort((a, b) => Number(b.remainder - a.remainder) || compareIDs(a.line.item_key, b.line.item_key))
  const residual = rounded(fractions.reduce((sum, f) => sum + f.remainder, 0n))
  for (const { line } of fractions.slice(0, Number(residual))) {
    line.tentative_full_month_micros = (BigInt(line.tentative_full_month_micros!) + 1n).toString()
  }
  if (quote.lines.length && !quote.unpriced.length) quote.tentative_full_month_micros = rounded(total).toString()
  if (hasMachines && sandboxComplete) quote.sandbox_today_full_month_micros = sandboxTotal.toString()
  return quote
}
