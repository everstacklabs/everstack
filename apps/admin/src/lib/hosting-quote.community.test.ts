import { expect, it } from 'vitest'
import { hostingQuoteLabels, parseHostingPrices, quoteHosting } from './hosting-quote'
import type { HostingRate } from './hosting-quote'

// Artificial micro amounts for the wire format. No files, network or wall clock.
const month = '2040-04'
const formula = { cpu: 'compute.vcpu', ram: 'compute.ram' } as const
const sandbox = { plan_tier: 'sample', hour_micros: '3', full_month_micros: '2160' }
const shape = (cpu: number, ram: number) => ({ class: 'linux-cpu' as const, cpu_millis: cpu, memory_mib: ram })

function sample() {
  const rates: HostingRate[] = [
    { key: 'compute.vcpu', selector: { metric: 'compute.vcpu' }, unit: 'vcpu_month', mode: 'priced',
      unit_micros: '1501', full_month_micros: null, sandbox_today: null },
    { key: 'compute.ram', selector: { metric: 'compute.ram' }, unit: 'ram_gb_month', mode: 'priced',
      unit_micros: '577', full_month_micros: null, sandbox_today: null },
    { key: 'compute.nano', selector: shape(250, 256), unit: 'copy_month', mode: 'priced',
      basis: 'sandbox', unit_micros: '70', full_month_micros: '70', sandbox_today: null, reason: 'unavailable' },
    { key: 'compute.small', selector: shape(500, 512), unit: 'copy_month', mode: 'priced',
      basis: 'sandbox', unit_micros: '700', full_month_micros: '700', sandbox_today: { ...sandbox } },
    { key: 'compute.medium', selector: shape(1000, 1024), unit: 'copy_month', mode: 'formula',
      basis: 'sandbox', unit_micros: null, full_month_micros: '2078', sandbox_today: null, reason: 'unavailable', formula },
    { key: 'compute.formula', selector: { class: 'linux-cpu' }, unit: 'copy_month', mode: 'formula',
      basis: 'sandbox', unit_micros: null, full_month_micros: null, sandbox_today: null, reason: 'unavailable', formula },
    { key: 'database.postgres.sample', selector: { engine: 'postgres', size_id: 'sample' },
      unit: 'service_month', mode: 'priced', unit_micros: '19', full_month_micros: '19',
      bundle_bytes: '2147483648', sandbox_today: null },
    { key: 'egress.bucket', selector: { metric: 'egress.bucket' }, unit: 'gb', mode: 'pending',
      unit_micros: null, full_month_micros: null, sandbox_today: null },
  ]
  return {
    month, effective_month: month, schema_version: 2, version: 1, sha256: 'a'.repeat(64),
    currency: 'USD', tentative: true, show_prices: true, basis: 'sandbox', rates, allowances: [],
  }
}

const web = { item_key: 'web', rate_key: 'compute.small', count: 2 }

it('withholds quotes for missing, unpublished, stale or incomplete prices', () => {
  const raw = sample()
  expect(parseHostingPrices(raw, month)).not.toBeNull()
  expect(parseHostingPrices(raw, '2040-05')).toBeNull()
  for (const change of [
    { show_prices: false }, { show_prices: 'true' }, { schema_version: 3 }, { version: 0 },
    { sha256: 'invalid' }, { effective_month: '2040-05' }, { currency: 'EUR' },
    { tentative: false }, { basis: 'hosting' }, { allowances: [{ active: false }] },
    { rates: [] }, { rates: [...raw.rates, raw.rates[0]] },
    { rates: raw.rates.filter((r) => r.key !== 'compute.small') },
  ]) {
    expect(parseHostingPrices({ ...raw, ...change }, month)).toBeNull()
  }
  expect(quoteHosting(parseHostingPrices(null, month), [web])).toBeNull()
  expect(quoteHosting(undefined, [web])).toBeNull()
})

it('keeps storage in binary units and never substitutes zero for an unknown price', () => {
  const book = parseHostingPrices(sample(), month)
  expect(book?.byKey.get('database.postgres.sample')?.bundle_bytes).toBe('2147483648')
  const quote = quoteHosting(book, [web, { item_key: 'traffic', rate_key: 'egress.bucket', count: 1 }])
  expect(quote?.unpriced).toEqual(['traffic'])
  expect(quote?.lines[1].reason).toBe('price_pending')
  expect(quote?.tentative_full_month_micros).toBeUndefined()
  expect(hostingQuoteLabels.tentative).toMatch(/Tentative.*not charged/)
})

it('rejects inconsistent amounts, selectors, formulas and bundles', () => {
  for (const [key, patch] of [
    ['compute.medium', { full_month_micros: '0' }],
    ['compute.nano', { selector: shape(500, 512) }],
    ['compute.small', { unit_micros: '1040', full_month_micros: '1040' }],
    ['compute.small', { unit_micros: '69', full_month_micros: '69' }],
    ['compute.small', { unit_micros: 700 }],
    ['compute.ram', { unit_micros: '1.5' }],
    ['compute.vcpu', { unit_micros: '-1' }],
    ['compute.formula', { formula: { ...formula, cpu: 'compute.nano' } }],
    ['database.postgres.sample', { bundle_bytes: '2000000000' }],
    ['egress.bucket', { unit_micros: '0' }],
  ] as const) {
    const raw = sample()
    Object.assign(raw.rates.find((r) => r.key === key)!, patch)
    expect(parseHostingPrices(raw, month), key).toBeNull()
  }
})

it('keeps the original sandbox quote separate from later unavailable terms', () => {
  const raw = sample()
  const before = parseHostingPrices(raw, month)
  const small = raw.rates.find((r) => r.key === web.rate_key)!
  small.sandbox_today = null
  small.reason = 'unavailable'
  const after = parseHostingPrices(raw, month)
  expect(quoteHosting(before, [web])?.sandbox_today_full_month_micros).toBe('4320')
  const quote = quoteHosting(after, [web])
  expect(quote?.sandbox_today_full_month_micros).toBeUndefined()
  expect(quote?.tentative_full_month_micros).toBe('1400')
  expect(quote?.lines[0].sandbox_reason).toBe('unavailable')
})

it('uses verified fixed profiles, counts each item once and rejects conflicting copies', () => {
  const book = parseHostingPrices(sample(), month)
  const verified = { ...web, rate_key: 'compute.formula', verified_shape: shape(500, 512) }
  const quote = quoteHosting(book, [verified, verified, { ...web, item_key: 'old', existing: true }])
  expect(quote?.lines).toHaveLength(1)
  expect(quote?.lines[0].rate_key).toBe(web.rate_key)
  expect(quote?.tentative_full_month_micros).toBe('1400')
  expect(quoteHosting(book, [web, { ...web, count: 1 }])).toBeNull()
})
