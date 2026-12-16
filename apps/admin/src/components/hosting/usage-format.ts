import type { UsageLine, UsageSnapshot, UsageSummary } from '@/server/hosting-usage'

const monthFormat = new Intl.DateTimeFormat('en-US', { month: 'long', year: 'numeric', timeZone: 'UTC' })
const dateFormat = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC' })

export const monthName = (month: string) => monthFormat.format(new Date(month + '-01T00:00:00Z'))
export const dateName = (date: string) => dateFormat.format(new Date(date))
export const cutoff = (date: string) => dateName(date) + ', ' + new Date(date).toISOString().slice(11, 16) + ' UTC'

// All usage quantities, including reversals, are integer strings. Round once
// at display time without passing through a floating point dollar amount.
function decimal(value: bigint, divisor: bigint, digits = 2, minimum = 0) {
  const scale = 10n ** BigInt(digits)
  const absolute = value < 0n ? -value : value
  const rounded = (absolute * scale + divisor / 2n) / divisor
  const fraction = (rounded % scale).toString().padStart(digits, '0').replace(/0+$/, '').padEnd(minimum, '0')
  return (value < 0n ? '−' : '') + (rounded / scale).toLocaleString('en-US') + (fraction ? '.' + fraction : '')
}

export function usageDollars(micros: string) {
  const value = BigInt(micros)
  const amount = value < 0n ? -value : value
  const digits = amount && amount < 10_000n ? 6 : 2
  return (value < 0n ? '−$' : '$') + decimal(amount, 1_000_000n, digits, 2)
}

function units(value: bigint, scale: bigint, label: string, digits = 2) {
  const count = decimal(value, scale, digits)
  return count + ' ' + label + (count === '1' || count === '−1' ? '' : 's')
}

function computeTime(value: bigint, second: bigint, label: string) {
  const absolute = value < 0n ? -value : value
  if (absolute && absolute < 60n * second) return units(value, second, label + '-second', 3)
  if (absolute && absolute < 3_600n * second) return units(value, 60n * second, label + '-minute')
  return units(value, 3_600n * second, label + '-hour')
}

function size(bytes: bigint) {
  const absolute = bytes < 0n ? -bytes : bytes
  const [scale, label] = absolute >= 1_000_000_000n ? [1_000_000_000n, 'GB'] as const
    : absolute >= 1_000_000n ? [1_000_000n, 'MB'] as const
    : absolute >= 1_000n ? [1_000n, 'kB'] as const : [1n, 'B'] as const
  return decimal(bytes, scale) + ' ' + label
}

function duration(ms: bigint) {
  const absolute = ms < 0n ? -ms : ms
  if (absolute < 1_000n) return ms.toLocaleString('en-US') + ' ms'
  if (absolute < 60_000n) return decimal(ms, 1_000n, 3) + ' s'
  return absolute < 3_600_000n ? decimal(ms, 60_000n) + ' min' : decimal(ms, 3_600_000n) + ' h'
}

export function reading({ unit, quantity, quality }: Pick<UsageLine, 'unit' | 'quantity' | 'quality'>) {
  if (quantity === null || quality === 'unavailable') return 'Unavailable'
  const n = BigInt(quantity)
  const absolute = n < 0n ? -n : n
  switch (unit) {
    case 'copy_second': return computeTime(n, 1n, 'copy')
    case 'millicpu_second': return computeTime(n, 1_000n, 'vCPU')
    case 'mib_second': return absolute && absolute < 1_024n ? units(n, 1n, 'MiB-second') : computeTime(n, 1_024n, 'GiB')
    case 'millisecond': return duration(n)
    case 'byte': return size(n)
    case 'count': return n.toLocaleString('en-US')
    case 'micros': return usageDollars(quantity)
  }
}

export function allowanceText(item: UsageSnapshot['allowances'][number]) {
  if (item.scope === 'instance') return size(BigInt(item.quantity)) + ' storage capacity for this instance'
  const label = item.metric === 'sandbox.cpu' ? 'vCPU' : 'GiB'
  if (item.unlimited) return 'Unlimited ' + label + '-hours'
  if (item.quantity === null) return 'Unavailable'
  const seconds = BigInt(item.quantity)
  if (seconds > 0n && seconds < 36n) return units(seconds, 1n, label + '-second')
  return units(seconds, 3_600n, label + '-hour')
}

const sizes = new Map([
  ['nano', 'Nano'], ['small', 'Small'], ['medium', 'Medium'], ['large', 'Large'], ['xlarge', 'XLarge'],
])

export function shape(dimension: string) {
  if (!dimension) return ''
  const custom = /^custom-([1-9][0-9]*)-([1-9][0-9]*)$/.exec(dimension)
  if (custom) return decimal(BigInt(custom[1]), 1_000n, 3) + ' vCPU, ' + decimal(BigInt(custom[2]), 1n) + ' MiB'
  return sizes.get(dimension) ?? 'Size unavailable'
}

export const metricName = {
  compute: 'Compute',
  'compute.cpu': 'CPU',
  'compute.memory': 'Memory',
  'compute.sandbox_charge': 'Sandbox charge',
  'copies.current': 'Running copies',
  'copies.peak': 'Peak copies',
  build: 'Build time',
  'network.rx': 'Received',
  'network.tx': 'Sent',
  'network.coverage': 'Network sample time',
}

export function money(amount: string | null, quality: UsageLine['quality']) {
  return amount !== null && quality !== 'unavailable' ? usageDollars(amount) : undefined
}

export function amounts({ totals }: UsageSummary) {
  return {
    sandbox: money(totals.sandbox_charge_micros, totals.sandbox_quality),
    tentative: money(totals.estimate_micros, totals.estimate_quality),
  }
}

export const qualityText = { measured: 'Measured', estimated: 'Estimated', partial: 'Partial', unavailable: 'Unavailable' }

// The gateway supplies totals before paging. Never reconstruct a service
// charge from the number of copies, another size, or a different month.
export function pairCharges(lines: UsageLine[]) {
  const key = (line: UsageLine) => line.usage_month + '/' + line.dimension
  const charges = new Map(lines.filter((line) => line.metric === 'compute.sandbox_charge').map((line) => [key(line), line]))
  const pairs: { line: UsageLine; charge?: UsageLine }[] = []
  for (const line of lines) {
    if (line.metric === 'compute.sandbox_charge') continue
    const charge = line.metric === 'compute' ? charges.get(key(line)) : undefined
    if (charge) charges.delete(key(line))
    pairs.push({ line, charge })
  }
  // A settlement can correct the amount without changing compute seconds.
  for (const line of charges.values()) pairs.push({ line })
  return pairs
}
