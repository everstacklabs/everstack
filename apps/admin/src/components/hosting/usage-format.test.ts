import { expect, it } from 'vitest'
import { charge, compute, snapshot } from '@/server/hosting-usage.fixtures'
import { allowanceText, cutoff, monthName, pairCharges, reading, shape, usageDollars } from './usage-format'

it('keeps signed micros exact through display, including small corrections', () => {
  expect(usageDollars('0')).toBe('$0.00')
  expect(usageDollars('-1')).toBe('−$0.000001')
  expect(usageDollars('24775200')).toBe('$24.78')
  expect(usageDollars('-24775000')).toBe('−$24.78')
  expect(usageDollars('987654321012345678955000')).toBe('$987,654,321,012,345,678.96')
})

it('uses the UTC month and cutoff, independent of the browser time zone', () => {
  expect(monthName(snapshot.month)).toBe('December 2026')
  expect(cutoff('2026-12-01T00:01:12Z')).toBe('1 Dec 2026, 00:01 UTC')
})

it('distinguishes missing, measured zero, subsecond, negative and large readings', () => {
  expect(reading(compute)).toBe('372 copy-hours')
  expect(reading({ ...compute, quantity: null })).toBe('Unavailable')
  expect(reading({ ...compute, quantity: '0', quality: 'unavailable' })).toBe('Unavailable')
  expect(reading({ ...compute, quantity: '-7' })).toBe('−7 copy-seconds')
  expect(reading({ ...compute, quantity: '60' })).toBe('1 copy-minute')
  expect(reading({ ...compute, unit: 'millicpu_second', quantity: '60000' })).toBe('1 vCPU-minute')
  expect(reading({ ...compute, unit: 'mib_second', quantity: '61440' })).toBe('1 GiB-minute')
  expect(reading({ ...compute, unit: 'millicpu_second', quantity: '-1' })).toBe('−0.001 vCPU-seconds')
  expect(reading({ ...compute, unit: 'count', quantity: '0' })).toBe('0')
  expect(reading({ ...compute, unit: 'millisecond', quantity: '904' })).toBe('904 ms')
  expect(reading({ ...compute, unit: 'millisecond', quantity: '150000' })).toBe('2.5 min')
  expect(reading({ ...compute, unit: 'byte', quantity: '987654321012345678901' })).toBe('987,654,321,012.35 GB')
  expect(reading({ ...compute, unit: 'millicpu_second', quantity: '3600000' })).toBe('1 vCPU-hour')
  expect(reading({ ...compute, unit: 'mib_second', quantity: '3686400' })).toBe('1 GiB-hour')
  expect(reading({ ...compute, unit: 'mib_second', quantity: '1' })).toBe('1 MiB-second')
  expect(shape('small')).toBe('Small')
  expect(shape('custom-125-256')).toBe('0.125 vCPU, 256 MiB')
  expect(shape('unverified')).toBe('Size unavailable')
})

it('pairs a charge with the same size and usage month only, retaining standalone settlements', () => {
  const correction = { ...charge, usage_month: '2026-11', quantity: '-1' }
  const other = { ...charge, dimension: 'large' }
  expect(pairCharges([charge, correction, compute, other])).toEqual([{ line: compute, charge },
    { line: correction }, { line: other }])
})

it('labels allowances in their own units without subtracting this project’s usage', () => {
  const org = { scope: 'org', metric: 'sandbox.cpu', unit: 'vcpu_second', period_start: '2026-12-02T00:00:00Z',
    period_end: '2027-01-02T00:00:00Z', changed_during_period: false, quantity: '540000', unlimited: false } as const
  expect(allowanceText(org)).toBe('150 vCPU-hours')
  expect(allowanceText({ ...org, unlimited: true, quantity: null })).toBe('Unlimited vCPU-hours')
  expect(allowanceText({ scope: 'instance', metric: 'storage', unit: 'byte', quantity: '10000000000',
    period_start: null, period_end: null, changed_during_period: false, unlimited: false })).toBe('10 GB storage capacity for this instance')
})
