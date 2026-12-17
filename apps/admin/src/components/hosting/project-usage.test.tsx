// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterProvider, useRouterState } from '@tanstack/react-router'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { PageAccess } from '@/components/auth/page-access'
import { HostingScope } from '@/components/layout/shell/hosting-scope'
import { setActiveOrgId } from '@/lib/active-org'
import { HostingRedesign } from '@/lib/hosting-redesign'
import { pageResource } from '@/lib/page-resource'
import type { Environment } from '@/server/hosting-projects'
import { usageSearch, type ProjectUsage, type UsageRow } from '@/server/hosting-usage'
import { charge, compute, home, overview, project, service, snapshot, uncovered } from '@/server/hosting-usage.fixtures'
import { ProjectList } from './project-list'
import { ProductionPage } from './project-overview'
import { ProjectUsagePage } from './project-usage'
import { useProjectCapabilities } from './use-projects'

const session = vi.hoisted(() => ({ org: 'org', user: 'reader', base: 'https://gateway.example.test' }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.base }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: session.org }], user: { id: session.user } } } }),
}))

const production: Environment = {
  project: { id: project.project_id, name: 'Shop', slug: 'shop', revision: 1, production_id: 'env1' },
  id: 'env1', kind: 'production', slug: 'production', truncated: false, links: [],
  components: [{ id: 'web', slug: 'web', name: 'Web', kind: 'app', placement: 'placed', sandbox_id: 'box',
    app: { serving_release: 'live', url: 'https://shop.example.test', targets: 1, ready: 1, healthy: true } }],
  traffic: { partial: true, minutes: [{ requests: 2 }, { requests: null }, { requests: 10 }], p50_response_ms: 1.234 },
}
const path = '/hosting/shop/usage'
const api = '/v1/hosting/projects/project1/usage'
const caps = { enabled: true, hosting_redesign: true, usage: true, show_prices: true }
const permissions = ['sandboxes.view', 'sandboxes.read']

function Home() {
  const access = useProjectCapabilities()
  return access.data && <ProjectList caps={access.data} page={0} onPage={() => {}} />
}

function setup(options: {
  start?: string; redesign?: boolean; capabilities?: object; permissions?: string[]
  projects?: Environment['project'][]
  seed?: (client: QueryClient) => void
  resolveProduction?: () => Response | Promise<Response>
  respond?: (url: URL) => Response | Promise<Response>
} = {}) {
  const controls = {
    respond: options.respond ?? ((url: URL) => Response.json(url.pathname === '/v1/hosting/usage'
      ? home : url.searchParams.has('rows') ? overview : project)),
    capabilities: () => Response.json(options.capabilities ?? caps),
    permissions: options.permissions ?? permissions,
  }
  const calls: { path: string; signal: AbortSignal }[] = []
  const reads = () => calls.filter((call) => call.path.includes('/usage'))
  vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit) => {
    const parsed = new URL(url, session.base)
    const { pathname } = parsed
    calls.push({ path: pathname + parsed.search, signal: init.signal! })
    if (pathname === '/api/access/me') return Response.json({ enforced: true, permissions: controls.permissions })
    if (pathname === '/v1/hosting/capabilities') return controls.capabilities()
    if (pathname === '/v1/hosting/projects') return Response.json({ projects: options.projects ?? [production.project] })
    if (pathname === '/v1/hosting/projects/shop/environments/production') return options.resolveProduction?.() ?? Response.json(production)
    if (pathname === '/v1/hosting/unplaced') return Response.json({ resources: [], suggestions: [] })
    if (pathname.endsWith('ListSandboxInstances')) return Response.json({ instances: [] })
    if (pathname.endsWith('/usage')) return controls.respond(parsed)
    return Response.json({}, { status: 404 })
  }))
  const root = createRootRoute({ component: function Root() {
    const pathname = useRouterState({ select: (state) => state.location.pathname })
    return <PageAccess pathname={pathname}><Outlet /></PageAccess>
  } })
  const usage = createRoute({
    getParentRoute: () => root, path: '/hosting/$project/usage', validateSearch: usageSearch,
    component: function Page() {
      const navigate = usage.useNavigate()
      return <ProjectUsagePage slug={usage.useParams().project} search={usage.useSearch()}
        onChange={(search) => void navigate({ search })} />
    },
  })
  const router = createRouter({
    routeTree: root.addChildren([usage,
      createRoute({ getParentRoute: () => root, path: '/hosting', component: Home }),
      createRoute({ getParentRoute: () => root, path: '/hosting/$project/production',
        component: () => <ProductionPage slug="shop" /> }),
    ]),
    history: createMemoryHistory({ initialEntries: [options.start ?? path] }),
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  options.seed?.(client)
  const tree = () => <QueryClientProvider client={client}>
    <HostingRedesign value={options.redesign ?? true}><HostingScope><RouterProvider router={router} /></HostingScope></HostingRedesign>
  </QueryClientProvider>
  const view = render(tree())
  return {
    client, calls, controls, router, reads, rerender: () => view.rerender(tree()),
    refresh: (prefix = 'hosting-usage') => act(async () => {
      await client.invalidateQueries({ queryKey: [prefix] })
    }),
  }
}

beforeEach(() => {
  vi.setSystemTime(new Date('2026-12-17T00:00:00Z'))
  setActiveOrgId(session.org)
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('scrollTo', vi.fn())
  Object.assign(HTMLElement.prototype, { hasPointerCapture: () => false, scrollIntoView() {} })
})

afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  Object.assign(session, { org: 'org', user: 'reader', base: 'https://gateway.example.test' })
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

it.each([
  { redesign: false }, { capabilities: { ...caps, enabled: false } },
  { capabilities: { ...caps, hosting_redesign: false } }, { capabilities: { ...caps, usage: false } },
  { capabilities: { ...caps, usage: 'true' } }, { capabilities: { enabled: true, hosting_redesign: true } },
  { permissions: ['sandboxes.view'] },
  { permissions: ['sites.view'], capabilities: { ...caps, usage: false } },
])('keeps direct usage links unavailable without a positive project decision and read access: %j', async (options) => {
  const { calls } = setup(options)
  await screen.findByText('Not Found')
  expect(calls.some((call) => call.path.includes('/projects') || call.path.includes('/usage'))).toBe(false)
  expect(document.body.textContent).not.toContain('Usage')
})

it.each(['/hosting', '/hosting/shop/production'])('leaves %s unchanged with usage off even when prices are on', async (start) => {
  const { reads } = setup({ start, capabilities: { ...caps, usage: false } })
  await screen.findByRole('link', { name: start === '/hosting' ? 'Shop' : /Web/ })
  expect(reads()).toEqual([])
  expect(document.body.textContent).not.toMatch(/Usage|This month|Tentative|\$/)
})

it('reads the verified project as a member and distinguishes a proposal from sandbox charges', async () => {
  expect(pageResource(path)).toBe('sandboxes')
  const { reads } = setup()
  const section = await screen.findByRole('region', { name: 'By service' })
  expect(reads().map((call) => call.path)).toEqual([api])
  expect(document.querySelector('[data-ph-mask]')).toBeTruthy()
  expect(screen.getByText('16 Dec 2026, 12:00 UTC')).toBeTruthy()
  expect(screen.getByText('Before plan allowances and credits')).toBeTruthy()
  expect(screen.getByText('Proposed, not charged')).toBeTruthy()
  expect(screen.getByText('requests a minute')).toBeTruthy()
  expect(screen.getByText('1.2 ms')).toBeTruthy()
  expect(document.querySelectorAll('polyline')).toHaveLength(2)
  expect(document.body.textContent).not.toMatch(/\$34.78|\$0.00|[Ff]lags|private/)
  const button = within(section).getByRole('button', { name: /Web/ })
  expect(button.textContent).toContain('372 copy-hours')
  expect(button.textContent).toContain('$24.78')
  expect(button.textContent).toContain('$10.00')
  expect(button.getAttribute('aria-expanded')).toBe('false')
  fireEvent.click(button)
  expect(button.getAttribute('aria-expanded')).toBe('true')
  expect(within(section).getByText('Compute · Small')).toBeTruthy()
  expect(within(section).getByText('Measured')).toBeTruthy()
  fireEvent.click(button)
  expect(within(section).queryByText('Compute · Small')).toBeNull()
  expect(reads()).toHaveLength(1)
})

it('uses one home snapshot across grid and list, and goes to the project with no carried filters', async () => {
  const { reads, router } = setup({ start: '/hosting' })
  const link = await screen.findByRole('link', { name: /Usage for Shop/ })
  expect(link.getAttribute('href')).toBe(path)
  expect(link.textContent).toContain('$24.78')
  expect(link.textContent).toContain('$10.00')
  fireEvent.click(screen.getByRole('button', { name: 'List' }))
  expect(screen.getByRole('columnheader', { name: 'This month' })).toBeTruthy()
  expect(reads().map((call) => call.path)).toEqual(['/v1/hosting/usage'])
  fireEvent.click(screen.getByRole('link', { name: /Usage for Shop/ }))
  await screen.findByRole('region', { name: 'By service' })
  expect(router.state.location.href).toBe(path)
  expect(reads().map((call) => call.path)).toEqual(['/v1/hosting/usage', api])
})

it('says when Home stopped at 100 projects and still links a project it left out', async () => {
  const { reads, controls, refresh } = setup({ start: '/hosting', respond: () => Response.json({ ...home, projects: [], projects_truncated: true }) })
  const link = await screen.findByRole('link', { name: /Usage for Shop/ })
  expect(link.getAttribute('href')).toBe(path)
  expect(link.textContent).toContain('See usage')
  expect(screen.getByText('Usage here covers 100 projects. Open any other project to see its usage.')).toBeTruthy()
  controls.respond = () => Response.json({ ...home, projects: [] })
  await refresh()
  await waitFor(() => expect(screen.queryByText(/covers 100 projects/)).toBeNull())
  expect(screen.queryByRole('link', { name: /Usage for Shop/ })).toBeNull()
  expect(reads().every((item) => item.path === '/v1/hosting/usage')).toBe(true)
})

it('shows only confirmed shared capacity on a new account without estimating a remaining balance', async () => {
  const { reads } = setup({ start: '/hosting', projects: [], respond: () => Response.json({
    ...home, projects: [], allowances: [{ scope: 'org', metric: 'sandbox.memory', unit: 'gib_second',
      quantity: '540000', unlimited: false, period_start: '2026-12-01T00:00:00Z',
      period_end: '2027-01-01T00:00:00Z', changed_during_period: false }],
  }) })
  const capacity = await screen.findByText('150 GiB-hours')
  expect(capacity.closest('details')?.open).toBe(true)
  expect(screen.getByText(/shared across your organization/)).toBeTruthy()
  expect(reads().map((entry) => entry.path)).toEqual(['/v1/hosting/usage'])
  expect(document.body.textContent).not.toMatch(/remaining|\$/i)
})

it('opens the scoped Overview summary and links to both project and Production amounts', async () => {
  const { reads } = setup({ start: '/hosting/shop/production' })
  const trigger = await screen.findByRole('button', { name: /This month.*24.78/ })
  fireEvent.click(trigger)
  const dialog = within(await screen.findByRole('dialog', { name: 'This month' }))
  expect(dialog.getByText('16 Dec 2026, 12:00 UTC')).toBeTruthy()
  expect(dialog.getByRole('link', { name: 'View usage' }).getAttribute('href')).toBe(path)
  expect(dialog.getByRole('link', { name: 'Production only' }).getAttribute('href')).toBe(path + '?environment_id=env1')
  expect(reads().map((call) => call.path)).toEqual([api + '?rows=none'])
  fireEvent.click(dialog.getByRole('link', { name: 'Production only' }))
  await screen.findByRole('region', { name: 'By service' })
  expect(reads().at(-1)?.path).toBe(api + '?environment_id=env1')
})

it('compares only current sandbox charges in the Overview bars without projecting an end-of-month bill', async () => {
  const metrics = [compute, charge, { ...compute, dimension: 'medium', quantity: '300' },
    { ...charge, dimension: 'medium', quantity: '12387600' }, { ...charge, usage_month: '2026-11', quantity: '-50000' }]
  setup({ start: '/hosting/shop/production', respond: () => Response.json({ ...overview,
    totals: { ...overview.totals, metrics, sandbox_charge_micros: '37112800', estimate_micros: '20000000' },
  }) })
  fireEvent.click(await screen.findByRole('button', { name: /This month.*37.11/ }))
  const panel = await screen.findByRole('dialog', { name: 'This month' })
  expect(within(panel).getByText('Sandbox charges by size')).toBeTruthy()
  expect(within(panel).getByText('5 copy-minutes')).toBeTruthy()
  expect(within(panel).getByText(/Totals include corrections/)).toBeTruthy()
  expect(Array.from(panel.querySelectorAll<HTMLElement>('.usage-bar i'), (el) => el.style.width)).toEqual(['100%', '50%'])
  expect(panel.textContent).not.toMatch(/end of|−\$0.05/)
})

it('keeps real quantities when show_prices is false, without retaining charge rows or totals', async () => {
  const { client } = setup({ capabilities: { ...caps, show_prices: false } })
  const section = await screen.findByRole('region', { name: 'By service' })
  fireEvent.click(within(section).getByRole('button', { name: /Web/ }))
  expect(document.body.textContent).toContain('372 copy-hours')
  expect(document.body.textContent).not.toMatch(/Tentative|\$|charges|price pending/)
  expect(JSON.stringify(client.getQueriesData({ queryKey: ['hosting-usage'] }))).not.toMatch(/24775200|10000000/)
})

it.each([false, true])('keeps missing history distinct from a covered empty month (%s)', async (covered) => {
  const data = covered ? { ...uncovered, ...snapshot, gaps: [] } : uncovered
  setup({ respond: () => Response.json(data) })
  await screen.findByText(covered ? 'No usage recorded' : 'No readings for this month')
  expect(document.body.textContent).not.toMatch(/\$0|0 copy-hours/)
  expect(screen.queryByText('Coverage unavailable') !== null).toBe(!covered)
})

it('reports measured zero, partial network readings, confirmed allowances and late corrections separately', async () => {
  const base = { ...service, ...compute, estimate_micros: null, dimension: '' }
  const rows: UsageRow[] = [
    { ...base, metric: 'copies.current', unit: 'count', quantity: '0' },
    { ...base, metric: 'network.rx', unit: 'byte', quantity: '1100000000', quality: 'partial' },
    { ...base, metric: 'network.coverage', unit: 'millisecond', quantity: '120000', quality: 'partial' },
    { ...base, metric: 'build', unit: 'millisecond', quantity: '9400', estimate_micros: '0' },
    { ...service, ...charge, quantity: '-50400', usage_month: '2026-11' },
  ]
  const report: ProjectUsage = {
    ...project, rows, components: [{ ...service, name: null }], started_at: '2026-12-12T14:10:00Z',
    gaps: ['collection_interrupted', 'network_partial', 'build_incomplete', 'database_unavailable', 'hidden_new_code'],
    totals: { ...project.totals, metrics: rows, sandbox_quality: 'partial', estimate_quality: 'partial' },
    allowances: [{ scope: 'org', metric: 'sandbox.cpu', unit: 'vcpu_second', quantity: '540000', unlimited: false,
      period_start: '2026-12-06T00:00:00Z', period_end: '2027-01-06T00:00:00Z', changed_during_period: true }],
  }
  setup({ respond: () => Response.json(report) })
  const totals = within(await screen.findByRole('region', { name: 'By resource' }))
  expect(screen.getByText('12 Dec 2026, 14:10 UTC')).toBeTruthy()
  expect(screen.getByText(/Some builds have no recorded finish time/)).toBeTruthy()
  expect(screen.getByText(/Known estimates only/)).toBeTruthy()
  expect(screen.getByText(/Known charges only/)).toBeTruthy()
  expect(screen.getByRole('button', { name: /Unnamed app 1/ })).toBeTruthy()
  expect(totals.getByText('0')).toBeTruthy()
  expect(totals.getByText('1.1 GB')).toBeTruthy()
  expect(totals.getByText('2 min')).toBeTruthy()
  expect(totals.getByText('9.4 s')).toBeTruthy()
  expect(totals.getByText('Included')).toBeTruthy()
  expect(totals.getByText('Correction for November 2026')).toBeTruthy()
  expect(totals.getByText('−$0.05')).toBeTruthy()
  expect(screen.getByText(/already part of compute time/)).toBeTruthy()
  expect(screen.getByText(/sampled machine traffic only/)).toBeTruthy()
  fireEvent.click(screen.getByText('Plan allowances'))
  expect(screen.getByText('150 vCPU-hours')).toBeTruthy()
  expect(screen.getByText(/6 Dec 2026 to 6 Jan 2027/)).toBeTruthy()
  fireEvent.click(screen.getByText('What’s excluded'))
  expect(screen.getByText(/doesn’t cover databases/)).toBeTruthy()
  expect(document.body.textContent).not.toMatch(/hidden_new_code|144 vCPU-hours|component_id/)
})

it('uses the app selectors, resets dependent URL filters, and restores filtered state on Back', async () => {
  const { reads, router } = setup({ respond: (url) => {
    if (url.searchParams.has('month')) return Response.json({ ...uncovered, month: '2026-11', months: ['2026-11'] })
    return Response.json({ ...project, months: ['2026-12', '2026-11'] })
  } })
  const serviceSelect = await screen.findByRole('combobox', { name: 'Service' })
  fireEvent.keyDown(serviceSelect, { key: 'Enter' })
  const web = await screen.findByRole('option', { name: 'Web' })
  fireEvent.keyDown(web, { key: 'Enter' })
  await waitFor(() => expect(reads().at(-1)?.path).toBe(api + '?environment_id=env1&component_id=web'))
  await screen.findByRole('button', { name: 'Clear filters' })
  expect(document.activeElement).toBe(screen.getByRole('combobox', { name: 'Service' }))
  expect(screen.queryByText('requests a minute')).toBeNull()
  fireEvent.keyDown(screen.getByRole('combobox', { name: 'Environment' }), { key: 'ArrowDown' })
  fireEvent.keyDown(await screen.findByRole('option', { name: 'All environments' }), { key: 'Enter' })
  await waitFor(() => expect(router.state.location.href).toBe(path))
  await screen.findByText('requests a minute')
  act(() => router.history.back())
  await screen.findByRole('button', { name: 'Clear filters' })
  expect(router.state.location.search).toEqual({ environment_id: 'env1', component_id: 'web' })
  fireEvent.keyDown(screen.getByRole('combobox', { name: 'UTC month' }), { key: 'Enter' })
  fireEvent.keyDown(await screen.findByRole('option', { name: 'November 2026' }), { key: 'Enter' })
  await screen.findByText('No readings for this month')
  expect(document.activeElement).toBe(screen.getByRole('combobox', { name: 'UTC month' }))
  expect(reads().at(-1)?.path).toBe(api + '?month=2026-11')
  expect(router.state.location.search).toEqual({ month: '2026-11' })
  expect(document.body.textContent).not.toMatch(/requests a minute|\$24.78/)
})

it('shows no project data for an invalid filter and only reads an unfiltered report after explicit reset', async () => {
  const { calls, reads } = setup({ start: path + '?month=2027-01' })
  await screen.findByText('Invalid usage filters')
  expect(calls.some((item) => item.path.includes('/projects'))).toBe(false)
  fireEvent.click(screen.getByRole('button', { name: 'Reset filters' }))
  await screen.findByRole('region', { name: 'By service' })
  expect(reads().map((item) => item.path)).toEqual([api])
})

it('loads a split service from one revision with the original filters and keeps full-report totals', async () => {
  const { reads } = setup({ start: path + '?environment_id=env1', respond: (url) =>
    Response.json(url.searchParams.has('after') ? { ...project, rows: [project.rows[1]] }
      : { ...project, rows: [project.rows[0]], next: 'key+/=' }) })
  const section = await screen.findByRole('region', { name: 'By service' })
  expect(section.textContent).not.toContain('$24.78')
  expect(section.textContent).toContain('Sandbox charge pending')
  expect(screen.getByText('Sandbox charges').parentElement?.textContent).toContain('$24.78')
  fireEvent.click(screen.getByRole('button', { name: 'Load more readings' }))
  await within(section).findByText('$24.78')
  expect(within(section).getAllByRole('button', { name: /Web/ })).toHaveLength(1)
  expect(reads().map((item) => item.path)).toEqual([api + '?environment_id=env1', api + '?environment_id=env1&after=key%2B%2F%3D'])
  expect(document.body.textContent).not.toContain('$49.56')
  expect(screen.queryByText('Load more readings')).toBeNull()
})

it('keeps matching service IDs in different environments distinct and focuses the newly loaded row', async () => {
  const other = { ...service, environment_id: 'env2' }
  const report = { ...project,
    environments: [...project.environments, { environment_id: 'env2', name: null }],
    components: [...project.components, { ...other, name: null }],
  }
  setup({ respond: (url) => Response.json(url.searchParams.has('after')
    ? { ...report, rows: [{ ...compute, ...other, quantity: '60' }, { ...charge, ...other }] }
    : { ...report, next: 'next' }) })
  const more = await screen.findByRole('button', { name: 'Load more readings' })
  more.focus()
  fireEvent.click(more, { detail: 0 })
  const extra = await screen.findByRole('button', { name: /Unnamed app 2/ })
  expect(document.activeElement).toBe(extra)
  expect(extra.textContent).toContain('Unnamed environment 2')
  expect(extra.textContent).toContain('1 copy-minute')
  expect(screen.getByRole('button', { name: /Web/ }).textContent).toContain('372 copy-hours')
})

it.each(['revised', 'conflict'])('restarts from page one on a %s cursor without mixing snapshots', async (mode) => {
  let requests = 0
  const { reads } = setup({ respond: () => {
    requests++
    if (requests === 1) return Response.json({ ...project, next: 'more' })
    if (requests === 2) return mode === 'conflict' ? Response.json({}, { status: 409 })
      : Response.json({ ...project, revision: 'c'.repeat(64) })
    return Response.json(uncovered)
  } })
  fireEvent.click(await screen.findByRole('button', { name: 'Load more readings' }))
  await screen.findByText('No readings for this month')
  expect(document.body.textContent).not.toContain('$')
  expect(reads().map((item) => item.path)).toEqual([api, api + '?after=more', api])
})

it.each(['org', 'base', 'user'] as const)('aborts in-flight reads and never exposes the previous %s’s data', async (field) => {
  const { controls, reads, rerender, client } = setup()
  await screen.findByRole('region', { name: 'By service' })
  controls.respond = () => new Promise(() => {})
  void client.refetchQueries({ queryKey: ['hosting-usage'] })
  await waitFor(() => expect(reads()).toHaveLength(2))
  act(() => {
    session[field] += '-new'
    setActiveOrgId(session.org)
    rerender()
  })
  expect(document.body.textContent).not.toMatch(/\$24.78|\$10.00|372 copy-hours/)
  await waitFor(() => expect(reads()).toHaveLength(3))
  expect(reads()[1].signal.aborted).toBe(true)
  const active = client.getQueryCache().findAll({ queryKey: ['hosting-usage'] }).filter((query) => query.isActive())
  expect(active).toHaveLength(1)
  expect(active[0].queryKey.slice(1, 4)).toEqual([session.base, session.org, session.user])
})

it.each(['capability', 'access', 'refresh'] as const)('drops usage when %s is revoked or fails during a pending GET', async (cause) => {
  const { controls, reads, client, refresh } = setup()
  await screen.findByRole('region', { name: 'By service' })
  controls.respond = () => new Promise(() => {})
  void client.refetchQueries({ queryKey: ['hosting-usage'] })
  await waitFor(() => expect(reads()).toHaveLength(2))
  controls.permissions = cause === 'access' ? ['sandboxes.view'] : permissions
  controls.capabilities = () => cause === 'refresh' ? Response.json({}, { status: 503 }) : Response.json({ ...caps, usage: false })
  await refresh(cause === 'access' ? 'access' : 'hosting-capabilities')
  await screen.findByText('Not Found')
  expect(reads()[1].signal.aborted).toBe(true)
  expect(document.body.textContent).not.toContain('$')
  await waitFor(() => expect(client.getQueriesData({ queryKey: ['hosting-usage'] })).toHaveLength(0))
})

it('suppresses stale and private material on a failed refresh, then retries from a clean report', async () => {
  const { controls, refresh, reads } = setup()
  await screen.findByRole('region', { name: 'By service' })
  controls.respond = () => Response.json({ error: 'private error' }, { status: 503 })
  await refresh()
  await screen.findByText('Couldn’t load usage.')
  expect(document.body.textContent).not.toMatch(/\$|Web|private error/)
  controls.respond = () => Response.json(project)
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await screen.findByRole('region', { name: 'By service' })
  expect(reads().map((item) => item.path)).toEqual([api, api, api])
})

it('aborts a superseded filter request before a slow response can replace the new selection', async () => {
  const { reads, router } = setup({ respond: (url) => url.searchParams.has('component_id')
    ? new Promise(() => {}) : Response.json(project) })
  await screen.findByRole('region', { name: 'By service' })
  await act(async () => { await router.navigate({ to: '/hosting/$project/usage', params: { project: 'shop' }, search: { component_id: 'web' } }) })
  await waitFor(() => expect(reads()).toHaveLength(2))
  expect(document.body.textContent).not.toContain('$')
  await act(async () => { await router.navigate({ to: '/hosting/$project/usage', params: { project: 'shop' }, search: {} }) })
  await screen.findByRole('region', { name: 'By service' })
  expect(reads()[1].signal.aborted).toBe(true)
})

it('expires prices immediately on a show_prices change and discards a stale home snapshot on error', async () => {
  const { refresh, controls, reads } = setup({ start: '/hosting' })
  await screen.findByRole('link', { name: /Usage for Shop.*24.78/ })
  controls.capabilities = () => Response.json({ ...caps, show_prices: false })
  await refresh('hosting-capabilities')
  await screen.findByRole('link', { name: /Usage for Shop.*372 copy-hours/ })
  expect(document.body.textContent).not.toContain('$')
  controls.respond = () => Response.json({}, { status: 503 })
  await refresh()
  await screen.findByText('Couldn’t load this month’s usage.')
  expect(document.body.textContent).not.toContain('372 copy-hours')
  expect(reads().every((item) => item.path === '/v1/hosting/usage')).toBe(true)
})

it('expires the December report at midnight UTC and requests January without a manual refresh', async () => {
  vi.useRealTimers()
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-31T23:59:58Z'))
  const { reads, controls } = setup()
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
  for (let step = 0; step < 6; step++) await advance(50)
  expect(document.body.textContent).toContain('$24.78')
  let finish!: (response: Response) => void
  controls.respond = () => new Promise((resolve) => { finish = resolve })
  await advance(1_710)
  expect(reads().map((item) => item.path)).toEqual([api, api])
  expect(document.body.textContent).not.toMatch(/December 2026|\$24.78/)
  finish(Response.json({ ...uncovered, month: '2027-01' }))
  await advance(50)
  expect(document.body.textContent).toContain('January 2027')
  expect(document.body.textContent).not.toContain('$')
})

// Each refresh is a full ledger read. A slow one must not overlap the next
// minute, and a failure must not repeat the same read every minute.
it('never stacks a slow refresh and backs off for five minutes after a failed one', async () => {
  vi.useRealTimers()
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-12-17T00:00:00Z'))
  const { reads, controls } = setup()
  const advance = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms) })
  for (let step = 0; step < 6; step++) await advance(50)
  expect(document.body.textContent).toContain('$24.78')
  let finish!: (response: Response) => void
  controls.respond = () => new Promise((resolve) => { finish = resolve })
  await advance(60_000)
  expect(reads()).toHaveLength(2)
  await advance(60_000)
  expect(reads()).toHaveLength(2)
  finish(Response.json({}, { status: 503 }))
  await advance(50)
  expect(document.body.textContent).toContain('Couldn’t load usage.')
  controls.respond = () => Response.json(project)
  await advance(60_000)
  expect(reads()).toHaveLength(2)
  await advance(240_100)
  await advance(50)
  expect(reads()).toHaveLength(3)
  expect(document.body.textContent).toContain('$24.78')
})

it('rechecks a warm slug and a cached report before exposing any names, readings or amounts', async () => {
  const key = [session.base, session.org, session.user]
  let confirmProject!: (value: Response) => void
  let confirmReport!: (value: Response) => void
  const { reads, calls } = setup({
    seed: (client) => {
      client.setQueryData(['hosting-production', ...key, 'shop'], {
        ...production, project: { ...production.project, name: 'Old project', id: 'previous' },
      })
      client.setQueryData(['hosting-usage', ...key, 'detail', project.project_id, snapshot.month, true, {}], {
        pages: [project], pageParams: [undefined],
      })
    },
    resolveProduction: () => new Promise((resolve) => { confirmProject = resolve }),
    respond: () => new Promise((resolve) => { confirmReport = resolve }),
  })
  await waitFor(() => expect(calls.some((item) => item.path.endsWith('/production'))).toBe(true))
  expect(reads()).toHaveLength(0)
  expect(document.body.textContent).not.toContain('Old project')
  confirmProject(Response.json(production))
  await waitFor(() => expect(reads().map((item) => item.path)).toEqual([api]))
  expect(document.body.textContent).not.toMatch(/Old project|372 copy-hours|\$/)
  confirmReport(Response.json(uncovered))
  await screen.findByText('No readings for this month')
  expect(document.body.textContent).not.toMatch(/Old project|372 copy-hours|\$/)
})

it.each(['/hosting', '/hosting/shop/production'])('cancels %s usage and removes visible prices when usage is revoked', async (start) => {
  const { controls, client, refresh, reads } = setup({ start })
  await screen.findByText(/24.78/)
  controls.respond = () => new Promise(() => {})
  void client.refetchQueries({ queryKey: ['hosting-usage'] })
  await waitFor(() => expect(reads()).toHaveLength(2))
  controls.capabilities = () => Response.json({ ...caps, usage: false })
  await refresh('hosting-capabilities')
  await waitFor(() => expect(reads()[1].signal.aborted).toBe(true))
  expect(document.body.textContent).not.toMatch(/This month|Tentative|\$|372 copy-hours/)
  expect(reads()).toHaveLength(2)
})

it('revalidates the selected filter immediately even when its cached response is still fresh', async () => {
  const search = { environment_id: 'env1', component_id: 'web' }
  let finish!: (value: Response) => void
  const { router, reads } = setup({
    seed: (client) => {
      client.setQueryData(['hosting-usage', session.base, session.org, session.user, 'detail',
        project.project_id, snapshot.month, true, search], { pages: [project], pageParams: [undefined] })
    },
    respond: (url) => url.searchParams.has('component_id') ? new Promise((resolve) => { finish = resolve })
      : Response.json(uncovered),
  })
  await screen.findByText('No readings for this month')
  await act(async () => { await router.navigate({ to: '/hosting/$project/usage', params: { project: 'shop' }, search }) })
  await waitFor(() => expect(reads().at(-1)?.path).toBe(api + '?environment_id=env1&component_id=web'))
  expect(document.body.textContent).not.toMatch(/Web|372 copy-hours|\$/)
  finish(Response.json({ ...project, totals: uncovered.totals, rows: [] }))
  await screen.findByText('No usage recorded')
  expect(document.body.textContent).not.toMatch(/372 copy-hours|\$/)
})
