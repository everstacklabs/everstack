import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import { readProjectUsage, readUsageHome, usageSearch } from './hosting-usage'
import { home, overview, pricing, project, service, snapshot, summary, uncovered } from './hosting-usage.fixtures'

vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gateway.example.test' }))

const scope = { base: 'https://gateway.example.test', org: 'active', currentMonth: snapshot.month, prices: true }
const signal = new AbortController().signal
const fetch = vi.fn()
const read = () => readProjectUsage(scope, project.project_id, {}, signal)
const respond = (value: unknown) => fetch.mockResolvedValueOnce(Response.json(value))

beforeEach(() => {
  vi.setSystemTime(new Date('2026-12-17T00:00:00Z'))
  setActiveOrgId(scope.org)
  vi.stubGlobal('fetch', fetch)
})

afterEach(() => {
  setActiveOrgId(null)
  vi.unstubAllGlobals()
  vi.useRealTimers()
  fetch.mockReset()
})

it('uses authenticated, cancellable Hosting GETs and keeps the project and home snapshots distinct', async () => {
  respond({ ...home, private_field: 'omitted' })
  respond(overview)
  respond(project)
  respond(project)
  const filters = { month: snapshot.month, environment_id: service.environment_id, component_id: service.component_id }
  expect(await readUsageHome(scope, signal)).toEqual(home)
  expect(await readProjectUsage(scope, project.project_id, {}, signal, 'summary')).toEqual(overview)
  expect(await read()).toEqual(project)
  expect(await readProjectUsage(scope, project.project_id, filters, signal, {
    after: 'opaque/+?=a', revision: project.revision,
  })).toEqual(project)
  expect(fetch.mock.calls.map(([url]) => url)).toEqual([
    '/usage', '/projects/project1/usage?rows=none', '/projects/project1/usage',
    '/projects/project1/usage?month=2026-12&environment_id=env1&component_id=web&after=opaque%2F%2B%3F%3Da',
  ].map((path) => scope.base + '/v1/hosting' + path))
  for (const [, options] of fetch.mock.calls) {
    expect(options).toMatchObject({ method: 'GET', credentials: 'include', cache: 'no-store', redirect: 'error',
      headers: { 'x-org-id': scope.org }, signal: expect.objectContaining({ aborted: false }) })
    expect(options.body).toBeUndefined()
  }
})

it('does not silently remove a malformed filter or send an invalid ID, repeated filter or a future month', async () => {
  const filters = { month: '2026-01', environment_id: 'production', component_id: 'web' }
  expect(usageSearch({ ...filters, after: 'stale', tenant: 'elsewhere' })).toEqual(filters)
  for (const bad of [{ month: '2027-01' }, { month: '2026-13' }, { month: ['2026-12'] },
    { environment_id: '../bad' }, { component_id: 'id?extras' }]) {
    expect(usageSearch(bad)).toEqual({ invalid: true })
    await expect(readProjectUsage(scope, 'safe', usageSearch(bad), signal)).rejects.toMatchObject({ status: 400 })
  }
  for (const bad of ['', '.', '..', 'x/y', '%2F', 'a b', 'other#page']) {
    await expect(readProjectUsage(scope, bad, {}, signal)).rejects.toMatchObject({ status: 400 })
  }
  expect(fetch).not.toHaveBeenCalled()
})

it('rejects data for another project, month, environment or service even on a successful response', async () => {
  for (const body of [{ project_id: 'other' }, { month: '2026-11' }, { components: [] }, { environments: [] },
    { components: [...project.components, ...project.components] }, { environments: [...project.environments, ...project.environments] },
    { rows: [{ ...project.rows[0], kind: 'worker' }] }, { revision: 'unscoped' }]) {
    respond({ ...project, ...body })
    await expect(read()).rejects.toMatchObject({ status: 0 })
  }
  respond({ ...project, components: [...project.components, { ...service, component_id: 'other', name: null }] })
  await expect(readProjectUsage(scope, project.project_id, { component_id: 'other' }, signal)).rejects.toMatchObject({ status: 0 })
  respond(project)
  await expect(readProjectUsage(scope, project.project_id, {}, signal, 'summary')).rejects.toMatchObject({ status: 0 })
  respond({ ...home, projects: [summary, summary] })
  await expect(readUsageHome(scope, signal)).rejects.toMatchObject({ status: 0 })
})

it('discards changed revisions and rejects a looping page cursor', async () => {
  for (const body of [{ revision: 'c'.repeat(64) }, { next: 'cursor' }]) {
    respond({ ...project, ...body })
    await expect(readProjectUsage(scope, project.project_id, {}, signal, {
      after: 'cursor', revision: project.revision,
    })).rejects.toMatchObject({ status: 409 })
  }
})

it('keeps missing coverage empty, strips both amounts and all charge rows when prices are disabled', async () => {
  respond(uncovered)
  expect(await read()).toEqual(uncovered)
  const hidden = { ...scope, prices: false }
  respond(project)
  respond(home)
  const report = await readProjectUsage(hidden, project.project_id, {}, signal)
  const grid = await readUsageHome(hidden, signal)
  expect(report.pricing).toBeNull()
  expect(report.rows).toEqual([{ ...project.rows[0], estimate_micros: null, pricing: null }])
  expect(grid.projects[0].totals).toEqual(report.totals)
  expect(JSON.stringify(report)).not.toMatch(/sandbox_charge"|24775200|10000000/)
  expect(report.totals.sandbox_charge_micros).toBeNull()
  expect(report.totals.estimate_micros).toBeNull()
})

it('preserves signed corrections and their original pricing, rejecting untrusted quantities or rates', async () => {
  const correction = { ...project.rows[0], usage_month: '2026-10', quantity: '-7200', estimate_micros: '-31500' }
  const updated = { ...pricing, version: 2, sha256: 'd'.repeat(64) }
  respond({ ...project, pricing: updated, rows: [correction], totals: { ...project.totals, metrics: [correction] } })
  expect((await read()).rows[0]).toEqual(correction)
  respond({ ...project, pricing: updated })
  await expect(read()).rejects.toMatchObject({ status: 0 })
  respond({ ...project, rows: [{ ...project.rows[1], pricing: null }] })
  await expect(read()).rejects.toMatchObject({ status: 0 })
  for (const patch of [{ quantity: 0 }, { quantity: '-0' }, { quantity: '1.0' }, { unit: 'byte' },
    { usage_month: '2027-01' }, { pricing: null }, { pricing: { ...pricing, tentative: false } }]) {
    respond({ ...project, rows: [{ ...correction, ...patch }] })
    await expect(read()).rejects.toMatchObject({ status: 0 })
  }
})

it.each([400, 401, 403, 404, 409, 503])('returns only the safe status for HTTP %i', async (status) => {
  fetch.mockResolvedValueOnce(Response.json({ error: 'private details' }, { status }))
  await expect(read()).rejects.toMatchObject({ status, message: 'Couldn’t load usage.' })
  expect(fetch).toHaveBeenCalledTimes(1)
})

it('checks the gateway, active organization, UTC boundary and cancellation before accepting results', async () => {
  await expect(readUsageHome({ ...scope, base: 'other' }, signal)).rejects.toMatchObject({ status: 403 })
  await expect(readUsageHome(scope, AbortSignal.abort())).rejects.toMatchObject({ name: 'AbortError' })
  expect(fetch).not.toHaveBeenCalled()
  fetch.mockImplementationOnce(() => { setActiveOrgId('new'); return Response.json(home) })
  await expect(readUsageHome(scope, signal)).rejects.toMatchObject({ status: 403 })
  await expect(readUsageHome(scope, signal)).rejects.toMatchObject({ status: 403 })
  setActiveOrgId(scope.org)
  fetch.mockImplementationOnce(() => {
    vi.setSystemTime(new Date('2027-01-01T00:00:00Z'))
    return Response.json(project)
  })
  await expect(read()).rejects.toMatchObject({ status: 403 })
  expect(fetch).toHaveBeenCalledTimes(2)
})
