// @vitest-environment jsdom
// The scoped pages over a fake network: the real scoped client, overview
// reader and log history reader run, so a wrong request, a misread answer or
// a badly handled failure shows here. pages.test.tsx mocks those modules.
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DeploymentsPages, DeploymentsSettled } from '@/lib/hosting-redesign'
import type { DeploymentCard } from '@/server/hosting-deployments'
import type { ScopeEcho } from '@/server/hosting-scopes'
import * as world from './test-world'

type Call = { path: string; body: Record<string, unknown>; url: URL; signal?: AbortSignal }
type Answer = (call: Call) => unknown

const net = vi.hoisted(() => ({ calls: [] as unknown[], answers: {} as Record<string, unknown>, app: {} as Record<string, unknown>, path: '/', navigate: undefined as unknown, who: ['https://gw.test', 'org', 'user'] }))
const calls = () => net.calls as Call[]
const on = (path: string, answer: Answer) => { net.answers[path] = answer }
const asked = (end: string) => calls().filter((c) => c.path.endsWith(end))

vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  Link: ({ to, search: _, children, className, ...rest }: { to: string; search?: unknown; children: ReactNode; className?: string }) => <a href={to} className={className} {...rest}>{children}</a>,
  DefaultGlobalNotFound: () => <p data-testid="not-found">Not found</p>,
  useLocation: () => ({ pathname: net.path, search: {} }),
  useNavigate: () => net.navigate,
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gw.test' }))
vi.mock('@/hooks/use-hosting-capabilities', async (original) => ({ ...(await original<object>()), useHostingIdentity: () => net.who }))
vi.mock('@/hooks/auth/use-auth', () => ({ useSession: () => ({ data: { user: { organizations: [{ id: 'org', name: 'acme', slug: 'acme' }] } } }) }))
vi.mock('@/hooks/deployments/use-sandbox', () => ({
  useSandboxInstance: () => ({ data: { config: { cpuLimit: 2, memoryMb: 4096 } } }),
  useSandboxMachines: () => ({ data: { sizes: [{ id: 'medium', cpu: 2, memoryMb: 4096 }] } }),
}))
vi.mock('@/components/deployments/sandbox/deployments/use-deployments', () => ({ useDeployments: (id: string) => ({ app: id ? net.app : undefined }) }))
vi.mock('@/components/deployments/sandbox/events-list', () => ({ useActivityEvents: () => ({ events: [], isLoading: false, error: null }), isFailure: () => false, eventLabel: () => 'Started' }))
vi.mock('@/components/hosting/use-projects', () => ({
  useProjectCapabilities: () => ({ data: { redesign: true, enabled: true, write: true, production: true, place: true } }),
  useProjects: () => ({ data: [] }),
  productionQuery: () => ({ queryKey: ['production'], enabled: false, queryFn: async () => null }),
}))
vi.mock('@/components/hosting/app-card', () => ({ ReleaseImage: () => <img alt="" /> }))
vi.mock('@/components/hosting/start-palette', () => ({ StartPalette: () => null, useStartPalette: () => ({ open: vi.fn(), toggle: vi.fn(), dialog: null }) }))
vi.mock('@/components/hosting/start-github', () => ({ useInstallations: () => ({ list: { data: [] } }), useRepositories: () => ({ data: { repositories: [] } }) }))

const { ProjectScopeRoute, ThingScopeRoute, UnplacedRoute } = await import('./pages')

const SCOPES = '/v1/hosting/scopes'
const status = (code: number, headers: Record<string, string> = {}) => new Response(JSON.stringify({ error: code === 404 ? 'not found' : 'no' }), { status: code, headers })
let cards: DeploymentCard[]
let thing: keyof typeof world.THINGS

function echoOf(body: Record<string, unknown>): ScopeEcho {
  return world.resolved(body.kind ? 'resource' : 'environment', 'owner', thing).scope
}

beforeEach(() => {
  thing = 'storefront'
  cards = world.overview('busy').cards
  Object.assign(net, { calls: [], answers: {}, path: '/', navigate: vi.fn(), who: ['https://gw.test', 'org', 'user'], app: { domain: 'shop.example.dev', url: 'https://shop.example.dev' } })
  on(`${SCOPES}/overview`, () => ({ ...world.overview('busy'), cards }))
  on(`${SCOPES}/resolve`, ({ url }) => {
    const kind = url.searchParams.get('kind')
    if (!kind) return world.resolved('environment')
    const t = world.THINGS[thing]
    const id = url.searchParams.get('id')
    return kind === t.kind && (id === t.id || id === t.slug) ? world.resolved('resource', 'owner', thing) : status(404)
  })
  on(`${SCOPES}/logs/list`, ({ body }) => world.logs('busy', echoOf(body)))
  on(`${SCOPES}/logs/count`, ({ body }) => world.counts('busy', echoOf(body)))
  on(`${SCOPES}/logs/stream`, () => new Promise(() => {}))
  on(`${SCOPES}/activity/list`, ({ body }) => world.activity('busy', echoOf(body)))
  on(`${SCOPES}/metrics/series`, ({ body }) => world.metrics('busy', echoOf(body)))
  on(`${SCOPES}/usage/list`, ({ body }) => world.usage('busy', echoOf(body)))
  vi.stubGlobal('fetch', async (input: string, init: RequestInit = {}) => {
    const url = new URL(input)
    const call: Call = { path: url.pathname, url, body: init.body ? JSON.parse(init.body as string) : {}, signal: init.signal ?? undefined }
    net.calls.push(call)
    const answer = net.answers[url.pathname] as Answer | undefined
    if (!answer) return new Response('404 page not found', { status: 404 })
    const out = await answer(call)
    return out instanceof Response ? out : new Response(JSON.stringify(out), { status: 200 })
  })
})
afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.useRealTimers() })

function show(page: ReactNode, pages = true) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(
    <QueryClientProvider client={client}>
      <DeploymentsPages value={pages}><DeploymentsSettled value>{page}</DeploymentsSettled></DeploymentsPages>
    </QueryClientProvider>,
  )
  return { ...view, client }
}
const app = (feature?: string) => <ThingScopeRoute project="shop" env="production" thing="storefront" feature={feature} />
const project = (feature?: string) => <ProjectScopeRoute project="shop" env="production" feature={feature} />
const settled = (root: HTMLElement) => waitFor(() => expect(root.querySelector('[aria-busy="true"]')).toBeNull())
/** Reads again and lets the answer reach the screen, so a check after it sees the result. */
const refresh = (client: QueryClient, key: string) => act(async () => {
  await client.refetchQueries({ queryKey: [key] })
  await new Promise((done) => setTimeout(done, 30))
})

describe('switched off', () => {
  it.each([['project', project()], ['app', app()], ['logs', app('logs')], ['loose', <UnplacedRoute kind="app" id="sb-loose" />]])('%s asks the gateway nothing at all', (_, page) => {
    show(page, false)
    expect(screen.getByTestId('not-found')).toBeTruthy()
    expect(calls()).toEqual([])
  })
})

describe('log lines', () => {
  it('asks for the hour the label names', async () => {
    show(app())
    expect(await screen.findByText(/lines in acme, last hour/)).toBeTruthy()
    for (const { body } of [...asked('/logs/list'), ...asked('/logs/count')]) {
      const minutes = (Date.now() - Date.parse(body.from as string)) / 60_000
      expect(minutes).toBeGreaterThanOrEqual(60)
      expect(minutes).toBeLessThan(62)
    }
  })

  const history = (count: number) => Array.from({ length: count }, (_, i) => ({ block_id: 'b', seq: i, ts: world.ago(i), level: 'info', stream: 'stdout', line: `line ${i} minutes old`, source: 'app' }))

  it('a loose thing shows its newest lines first', async () => {
    on('/v1/sandbox/sb-loose/logs/history', () => ({ enabled: true, retention_days: 7, rows: history(20), next_cursor: '', has_more: false }))
    show(<UnplacedRoute kind="app" id="sb-loose" />)
    const slice = await screen.findByTestId('slice-logs')
    await within(slice).findByText('line 0 minutes old')
    expect([...slice.querySelectorAll('.dp-line-text')].map((el) => el.textContent)).toEqual([0, 1, 2, 3, 4, 5].map((i) => `line ${i} minutes old`))
  })

  it('a loose thing searches its whole history, not the page it holds, and pages back', async () => {
    on('/v1/sandbox/sb-loose/logs/history', ({ url }) => {
      const more = !url.searchParams.get('cursor')
      return { enabled: true, retention_days: 7, rows: more ? history(2) : [{ ...history(1)[0], seq: 99, line: 'from the page before' }], next_cursor: more ? 'next' : '', has_more: more }
    })
    show(<UnplacedRoute kind="app" id="sb-loose" feature="logs" />)
    fireEvent.click(await screen.findByRole('button', { name: 'Show older lines' }))
    expect(await screen.findByText('from the page before')).toBeTruthy()
    const [first, second] = asked('/logs/history')
    expect(second.url.searchParams.get('to')).toBe(first.url.searchParams.get('to'))
    fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'minutes' } })
    await waitFor(() => expect(asked('/logs/history').at(-1)!.url.searchParams.get('filter')).toBe(JSON.stringify([[{ field: 'text', op: 'contains', value: 'minutes' }]])))
  })

  it('five quick keys are one read, and the lines on screen stay until it answers', async () => {
    const { container } = show(app('logs'))
    await waitFor(() => expect(container.querySelectorAll('.dp-line').length).toBeGreaterThan(0))
    const before = asked('/logs/list').length
    let answer = (_: unknown) => {}
    on(`${SCOPES}/logs/list`, () => new Promise((resolve) => { answer = resolve }))
    const box = screen.getByRole('searchbox')
    for (const value of ['s', 'st', 'sto', 'stoc', 'stock']) fireEvent.change(box, { target: { value } })
    await waitFor(() => expect(asked('/logs/list').length).toBe(before + 1))
    expect(asked('/logs/list').at(-1)!.body.search).toBe('stock')
    expect(container.querySelectorAll('.dp-line').length).toBeGreaterThan(0)
    await act(async () => answer({ ...world.logs('busy', echoOf({ kind: 'app' })), rows: [] }))
    expect(await screen.findByText(/No lines match/)).toBeTruthy()
    expect(asked('/logs/list').length).toBe(before + 1)
  })

  it('keeps each copy\u2019s name when a search or a refresh returns other lines', async () => {
    const only = (machine: string) => ({ body }: Call) => {
      const page = world.logs('busy', echoOf(body))
      return { ...page, rows: page.rows.filter((row) => row.sandbox_id === machine) }
    }
    const { client, container } = show(app('logs'))
    const names = () => new Set([...container.querySelectorAll('.dp-line-who')].map((el) => el.textContent))
    await waitFor(() => expect(names()).toEqual(new Set(['storefront-1', 'storefront-2'])))
    on(`${SCOPES}/logs/list`, only('sb-store-2'))
    await refresh(client, 'scope-logs')
    expect(names()).toEqual(new Set(['storefront-2']))
    // A new copy that sorts first takes the next number, never an old one.
    on(`${SCOPES}/metrics/series`, ({ body }) => {
      const m = world.metrics('busy', echoOf(body))
      return { ...m, machines: [{ ...m.machines[0], sandbox_id: 'a-new-one' }, ...m.machines] }
    })
    await refresh(client, 'scope-metrics')
    expect(names()).toEqual(new Set(['storefront-2']))
  })
})

describe('a release that failed', () => {
  beforeEach(() => {
    cards[0] = { ...cards[0], rule: 'release_failed', release: { id: 'r-bad', at: world.ago(35) }, since_release: undefined, copies: undefined, preview_release: undefined }
  })

  it('is never called live or shipped', async () => {
    show(app())
    const setup = await screen.findByTestId('setup')
    expect(await screen.findByText(/^Release failed /)).toBeTruthy()
    expect(screen.queryByText(/Live since/)).toBeNull()
    expect(setup.textContent).not.toMatch(/Shipped/)
    expect(within(setup).getByText(/^Failed /).closest('a')!.getAttribute('href')).toBe('/hosting/apps/sb-store/releases/r-bad')
  })

  it('stands beside the release still serving, when the gateway names it', async () => {
    net.app = { ...net.app, active_release: 'r-good', history: [{ id: 'r-bad' }, { id: 'r-good', live_at: world.ago(300) }] }
    show(app())
    const setup = await screen.findByTestId('setup')
    expect((await within(setup).findByText(/^Shipped /)).closest('a')!.getAttribute('href')).toBe('/hosting/apps/sb-store/releases/r-good')
    expect(within(setup).getByText('Still serving')).toBeTruthy()
  })
})

describe('usage', () => {
  type Totals = Partial<NonNullable<ReturnType<typeof world.usage>['usage']>['totals']>
  const bill = (totals: Totals, gaps: string[] = []) => on(`${SCOPES}/usage/list`, ({ body }) => {
    const page = world.usage('busy', echoOf(body))
    return { ...page, usage: { ...page.usage, gaps, totals: { ...page.usage.totals, ...totals } } }
  })
  const none = { metrics: [], sandbox_charge_micros: null, sandbox_quality: 'unavailable' as const, estimate_micros: null, estimate_quality: 'unavailable' as const }

  it('shows the charge as the charge and an estimate as an estimate', async () => {
    bill({ sandbox_charge_micros: '3000000', sandbox_quality: 'measured' })
    show(app('usage'))
    const slice = await screen.findByTestId('slice-usage')
    expect((await within(slice).findByText('$3.00')).parentElement!.textContent).toMatch(/charged so far/)
    expect(within(slice).getByText('$7.60').parentElement!.textContent).toMatch(/Estimate, not charged/)
  })

  it('with no price says so, and never that nothing was billed', async () => {
    bill({ ...none, metrics: [{ metric: 'compute', quantity: '60', quality: 'measured', unit: 's', estimate_micros: null } as never] }, ['prices_unavailable'])
    show(app('usage'))
    expect(await screen.findByText('No price yet.')).toBeTruthy()
    expect(screen.queryByText(/Nothing billed/)).toBeNull()
  })

  it.each([
    ['a zero charge', { ...none, sandbox_charge_micros: '0', sandbox_quality: 'measured' as const }],
    ['no use at all', none],
  ])('says nothing was billed for %s', async (_, totals) => {
    bill(totals)
    show(app('usage'))
    expect(await screen.findByText('Nothing billed here this month.')).toBeTruthy()
    expect(screen.queryByText('No price yet.')).toBeNull()
  })

  it('never says nothing was billed beside an estimate', async () => {
    bill({ ...none, estimate_micros: '410000', estimate_quality: 'estimated' })
    show(app('usage'))
    expect(await screen.findByText('No price yet.')).toBeTruthy()
    expect(screen.getByText('$0.41').parentElement!.textContent).toMatch(/Estimate, not charged/)
    expect(screen.queryByText(/Nothing billed/)).toBeNull()
  })

  it('the project line never shows an estimate as the cost', async () => {
    const { container } = show(project())
    await settled(container)
    expect((await screen.findByText('This month')).parentElement!.textContent).toBe('This monthAbout $7.60, an estimate')
    cleanup()
    bill({ sandbox_charge_micros: '3000000', sandbox_quality: 'measured' })
    show(project())
    expect((await screen.findByText('This month')).parentElement!.textContent).toBe('This month$3.00 so far')
  })
})

describe('when a read fails', () => {
  const SLICES = [
    ['logs', 'scope-logs', '/logs/list', '.dp-line'], ['activity', 'scope-activity', '/activity/list', '.dp-feed-row'],
    ['metrics', 'scope-metrics', '/metrics/series', '.dp-figures'], ['usage', 'scope-usage', '/usage/list', '.dp-usage'],
  ] as const

  it.each(SLICES)('%s keeps what it shows through a failed refresh', async (slice, key, path, shown) => {
    const { client, container } = show(app())
    await settled(container)
    on(SCOPES + path, () => status(500))
    await refresh(client, key)
    expect(screen.getByTestId(`slice-${slice}`).querySelector(shown)).toBeTruthy()
    expect(screen.queryByText(/Couldn\u2019t load/)).toBeNull()
  })

  it.each(SLICES)('%s is hidden from a caller who may not read it, and stops asking', async (slice, _, path) => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    on(SCOPES + path, () => status(403))
    if (slice === 'logs') on(`${SCOPES}/logs/count`, () => status(403))
    const { container } = show(app())
    await settled(container)
    expect(screen.queryByTestId(`slice-${slice}`)).toBeNull()
    expect(screen.queryByText(/Couldn\u2019t load/)).toBeNull()
    const before = asked(path).length
    await act(async () => { await vi.advanceTimersByTimeAsync(130_000) })
    expect(asked(path).length).toBe(before)
  })

  it('a grown slice a caller may not read says so, and opens no stream', async () => {
    on(`${SCOPES}/logs/list`, () => status(403))
    show(app('logs'))
    expect(await screen.findByText('You can\u2019t read logs here.')).toBeTruthy()
    const streams = asked('/logs/stream').length
    await new Promise((done) => setTimeout(done, 50))
    expect(asked('/logs/stream').length).toBe(streams)
  })

  it('the page stays through a failed look-up, and goes on a 404', async () => {
    const { client, container } = show(app())
    await settled(container)
    on(`${SCOPES}/resolve`, () => status(503))
    await refresh(client, 'scope-resolve')
    expect(screen.getByTestId('thing-page')).toBeTruthy()
    on(`${SCOPES}/resolve`, () => status(404))
    await refresh(client, 'scope-resolve')
    expect(screen.getByTestId('not-found')).toBeTruthy()
    expect(screen.queryByTestId('thing-page')).toBeNull()
  })

  it('a 404 on one read clears its lines and has the page looked up again', async () => {
    const { client, container } = show(app())
    await settled(container)
    on(`${SCOPES}/logs/list`, () => status(404))
    on(`${SCOPES}/resolve`, () => status(404))
    await refresh(client, 'scope-logs')
    expect(await screen.findByTestId('not-found')).toBeTruthy()
  })

  it('a busy reader is asked again after the time it names', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let busy = true
    on(`${SCOPES}/logs/list`, ({ body }) => (busy ? status(429, { 'Retry-After': '4' }) : world.logs('busy', echoOf(body))))
    const { container } = show(app())
    await waitFor(() => expect(asked('/logs/list')).toHaveLength(1))
    busy = false
    await act(async () => { await vi.advanceTimersByTimeAsync(3_000) })
    expect(asked('/logs/list')).toHaveLength(1)
    await act(async () => { await vi.advanceTimersByTimeAsync(1_500) })
    expect(asked('/logs/list')).toHaveLength(2)
    await waitFor(() => expect(container.querySelectorAll('.dp-line').length).toBeGreaterThan(0))
  })

  it('the project page keeps its cards through a failed refresh', async () => {
    const { client, container } = show(project())
    await settled(container)
    on(`${SCOPES}/overview`, () => status(500))
    await refresh(client, 'deployments-overview')
    expect(screen.getAllByTestId('deploy-card').length).toBeGreaterThan(0)
  })
})

describe('metrics', () => {
  const at = (minutes: number) => world.ago(minutes)
  const requests = (points: { bucket: string; value: number }[], machineAt = at(0)) => on(`${SCOPES}/metrics/series`, ({ body }) => {
    const m = world.metrics('busy', echoOf(body))
    return { ...m, series: [{ kind: 'app', resource_id: 'sb-store', metric: 'requests', points }], machines: m.machines.map((x) => ({ ...x, at: machineAt })) }
  })
  const figure = async (label: string) => (await within(await screen.findByTestId('slice-metrics')).findByText(label)).parentElement!.textContent

  // It is 14:20: the bucket that began at 14:15 is not finished.
  it('a few requests are under one a minute, not none', async () => {
    requests([{ bucket: at(50), value: 21 }])
    show(app())
    expect(await figure('Requests')).toBe('Requestsunder 1 a minute')
  })

  it('divides by the finished quarters it counts, and leaves the unfinished one out', async () => {
    requests([{ bucket: at(65), value: 900 }, { bucket: at(50), value: 900 }, { bucket: at(35), value: 900 }, { bucket: at(20), value: 900 }, { bucket: at(5), value: 5 }])
    const { container } = show(app())
    expect(await figure('Requests')).toBe('Requests60 a minute')
    // A steady rate draws a level line: no dip at the end.
    const ys = [...container.querySelector('.dp-chart-line')!.getAttribute('d')!.matchAll(/,([\d.]+)/g)].map((m) => Number(m[1]))
    expect(new Set(ys.slice(-4)).size).toBe(1)
    expect(ys.at(-1)).toBe(Math.min(...ys))
  })

  it('leaves out machine readings that are no longer now', async () => {
    requests([], at(30))
    const { container } = show(app())
    await settled(container)
    expect(within(screen.getByTestId('slice-metrics')).queryByText('CPU')).toBeNull()
  })
})

describe('the chart', () => {
  it('keeps every failed bar inside the plot', async () => {
    on(`${SCOPES}/metrics/series`, ({ body }) => {
      const page = world.metrics('busy', echoOf(body))
      const step = 900_000
      const first = Date.parse(page.from) - (Date.parse(page.from) % step)
      const last = Date.parse(page.to) - (Date.parse(page.to) % step)
      const points = [first, last].map((at) => ({ bucket: new Date(at).toISOString(), value: 3 }))
      return { ...page, series: [{ kind: 'app', resource_id: 'sb-store', metric: 'failed_requests' as const, points }] }
    })
    const { container } = show(app())
    await waitFor(() => expect(container.querySelectorAll('.dp-chart-bad')).toHaveLength(2))
    for (const bar of container.querySelectorAll('.dp-chart-bad')) {
      const [x, width] = ['x', 'width'].map((name) => Number(bar.getAttribute(name)))
      expect(x).toBeGreaterThanOrEqual(0)
      expect(x + width).toBeLessThanOrEqual(100.0001)
    }
  })
})

describe('limits are said', () => {
  it('a count the gateway calls approximate is drawn as one', async () => {
    on(`${SCOPES}/logs/count`, ({ body }) => { const c = world.counts('busy', echoOf(body)); return { ...c, counts: c.counts.map((x) => ({ ...x, about: true })) } })
    show(app())
    expect(await screen.findByText('about 3,140 of about 48,210 lines in acme, last hour')).toBeTruthy()
    cleanup()
    show(project())
    expect(await screen.findByText('about 8,430 lines last hour')).toBeTruthy()
  })

  it('a full page of today\u2019s activity is "or more"', async () => {
    const rows = Array.from({ length: 50 }, (_, i) => ({ ...world.activity('busy', echoOf({})).rows[0], id: `x${i}`, occurred_at: new Date().toISOString() }))
    on(`${SCOPES}/activity/list`, ({ body }) => ({ scope: echoOf(body), rows, before: 'more' }))
    show(project())
    expect(await screen.findByText('50+ today')).toBeTruthy()
    cleanup()
    show(project('activity'))
    expect(await screen.findByText('Showing the latest 50.')).toBeTruthy()
  })

  it('a loose thing missing from a cut-short list is not called unknown', async () => {
    on(`${SCOPES}/overview`, () => ({ ...world.overview('busy'), truncated: true }))
    show(<UnplacedRoute kind="app" id="sb-beyond" />)
    expect(await screen.findByText(/more things than this page can look through/)).toBeTruthy()
    expect(screen.queryByTestId('not-found')).toBeNull()
  })
})

describe('opening a card', () => {
  it('looks the thing up once, then the moved address shows it without another read', async () => {
    thing = 'scratch'
    net.path = '/deployments/projects/shop/e1/services/sb-scratch'
    const tree = (env: string, id: string) => <ThingScopeRoute project="shop" env={env} thing={id} />
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    client.setQueryData(['deployments-overview', 'https://gw.test', 'org', 'user', '24h'], world.overview('busy'))
    const wrap = (page: ReactNode) => <QueryClientProvider client={client}><DeploymentsPages value><DeploymentsSettled value>{page}</DeploymentsSettled></DeploymentsPages></QueryClientProvider>
    const view = render(wrap(tree('e1', 'sb-scratch')))
    await screen.findByTestId('thing-page')
    expect(asked('/resolve').map((c) => c.url.searchParams.get('kind'))).toEqual(['sandbox'])
    view.rerender(wrap(tree('production', 'scratch')))
    expect(screen.getByTestId('thing-page')).toBeTruthy()
    expect(asked('/resolve')).toHaveLength(1)
  })
})

describe('every screen', () => {
  it.each([
    ['project usage', 'storefront', project('usage'), 'slice-usage', '$7.60'],
    ['project activity', 'storefront', project('activity'), 'slice-activity', /Ada changed SMTP_HOST/],
    ['app activity', 'storefront', app('activity'), 'slice-activity', /Mira shipped Storefront/],
    ['sandbox', 'scratch', <ThingScopeRoute project="shop" env="production" thing="scratch" />, 'slice-metrics', 'CPU'],
    ['sandbox usage', 'scratch', <ThingScopeRoute project="shop" env="production" thing="scratch" feature="usage" />, 'slice-usage', '$7.60'],
  ] as const)('%s draws its own reading', async (_, what, page, testId, text) => {
    thing = what
    show(page)
    expect(await within(await screen.findByTestId(testId)).findByText(text)).toBeTruthy()
  })
})

describe('Live', () => {
  type Stream = { call: Call; line: (id: string, text: string) => Promise<void>; many: (count: number) => Promise<void>; end: (reason: string) => Promise<void> }
  let streams: Stream[]
  let hidden: ReturnType<typeof vi.spyOn>
  const open = () => streams.filter((s) => !s.call.signal!.aborted)
  const wireLine = (call: Call, id: string, text: string, ms = 0) => JSON.stringify({ ...world.logs('busy', echoOf(call.body)).rows[0], id, ts: new Date(Date.now() + ms).toISOString(), level: 'info', stream: 'stdout', line: text })

  beforeEach(() => {
    streams = []
    hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false) as never
    on(`${SCOPES}/logs/stream`, (call) => {
      let out!: ReadableStreamDefaultController<Uint8Array>
      const send = (text: string) => act(async () => {
        // The answer is written even after the page let go: it must be ignored there.
        out.enqueue(new TextEncoder().encode(text))
        await new Promise((done) => setTimeout(done, 20))
      })
      streams.push({
        call,
        line: (id, text) => send(`event: line\ndata: ${wireLine(call, id, text)}\n\nevent: checkpoint\ndata: {"resume":"after-${id}"}\n\n`),
        many: (count) => send(Array.from({ length: count }, (_, i) => `event: line\ndata: ${wireLine(call, `m${i}`, `line ${i}`, i - count)}\n\n`).join('') + 'event: checkpoint\ndata: {"resume":"many"}\n\n'),
        end: (reason) => send(`event: end\ndata: {"reason":"${reason}"}\n\n`),
      })
      return new Response(new ReadableStream<Uint8Array>({ start: (c) => { out = c } }), { status: 200 })
    })
    // Each scope's and person's history says whose it is.
    on(`${SCOPES}/logs/list`, ({ body }) => {
      const page = world.logs('busy', echoOf(body), 1)
      return { ...page, rows: page.rows.map((row) => ({ ...row, id: `h-${body.id ?? 'env'}-${net.who[2]}`, line: `history of ${body.id ?? 'env'} for ${net.who[2]}` })) }
    })
  })
  afterEach(() => hidden.mockRestore())

  const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrap = (c: QueryClient, page: ReactNode) => (
    <QueryClientProvider client={c}><DeploymentsPages value><DeploymentsSettled value>{page}</DeploymentsSettled></DeploymentsPages></QueryClientProvider>
  )
  const lines = (root: HTMLElement) => [...root.querySelectorAll('.dp-line-text')].map((el) => el.textContent)
  async function follow(page: ReactNode = app('logs')) {
    const c = client()
    const view = render(wrap(c, page))
    await waitFor(() => expect(open()).toHaveLength(1))
    await settled(view.container)
    await streams[0].line('n1', 'from the first stream')
    expect(lines(view.container)).toContain('from the first stream')
    return { ...view, show: (next: ReactNode) => view.rerender(wrap(c, next)) }
  }

  it('lets go of its stream on leaving the page', async () => {
    const { unmount } = await follow()
    unmount()
    expect(open()).toHaveLength(0)
  })

  it('lets go on the way to another feature of the same app', async () => {
    const { show: go } = await follow()
    go(app('activity'))
    await screen.findByTestId('slice-activity')
    expect(open()).toHaveLength(0)
  })

  const tab = (shown: boolean) => act(() => {
    hidden.mockReturnValue(!shown as never)
    document.dispatchEvent(new Event('visibilitychange'))
  })
  const pause = (ms: number) => act(() => new Promise<void>((done) => setTimeout(done, ms)))

  it('holds none in a hidden tab, and opens a new one when shown', async () => {
    await follow()
    tab(false)
    expect(open()).toHaveLength(0)
    await pause(50)
    expect(streams).toHaveLength(1)
    tab(true)
    await waitFor(() => expect(open()).toHaveLength(1))
    expect(open()[0].call.body).not.toHaveProperty('resume')
  })

  // Each way the right to read can go while lines are followed. History
  // fails throughout: the lines must go by themselves, not by its answer.
  describe('no followed line outlives the right to read it', () => {
    const real = () => net.answers[`${SCOPES}/logs/stream`] as Answer
    it.each([
      ['a machine goes private or moves while followed', async () => { await streams[0].end('scope_changed') }],
      ['all access goes while followed', async () => { await streams[0].end('access_lost') }],
      ['the right changes in a hidden tab, and the gateway refuses with 409', async () => {
        const opens = real()
        on(`${SCOPES}/logs/stream`, () => { on(`${SCOPES}/logs/stream`, opens); return status(409) })
        tab(false); tab(true)
      }],
      ['all access goes in a hidden tab: 404', async () => { on(`${SCOPES}/logs/stream`, () => status(404)); tab(false); tab(true) }],
      ['all access goes in a hidden tab: 403', async () => { on(`${SCOPES}/logs/stream`, () => status(403)); tab(false); tab(true) }],
      ['a machine goes private in a hidden tab, with no word of it', async () => { tab(false); tab(true) }],
    ])('%s', async (_, happens) => {
      const { container } = await follow()
      const reads = asked('/logs/list').length
      on(`${SCOPES}/logs/list`, () => status(503))
      await happens()
      await pause(50)
      expect(lines(container)).not.toContain('from the first stream')
      expect(asked('/logs/list').length).toBeGreaterThan(reads)
    })

    it.each([409, 404, 403])('a reconnect answered %i', async (code) => {
      const { container } = await follow()
      const reads = asked('/logs/list').length
      await streams[0].end('unavailable')
      on(`${SCOPES}/logs/list`, () => status(503))
      on(`${SCOPES}/logs/stream`, () => status(code))
      await waitFor(() => expect(asked('/logs/stream')).toHaveLength(2), { timeout: 3000 })
      await pause(50)
      expect(lines(container)).not.toContain('from the first stream')
      expect(asked('/logs/list').length).toBeGreaterThan(reads)
    })

    it('a Live that stopped for good, in a hidden tab', async () => {
      const { container } = await follow()
      on(`${SCOPES}/logs/list`, () => status(503))
      on(`${SCOPES}/logs/stream`, () => status(422))
      await streams[0].end('unavailable')
      expect(await screen.findByText('There is too much here to follow live.', {}, { timeout: 3000 })).toBeTruthy()
      expect(lines(container)).toContain('from the first stream')
      const reads = asked('/logs/list').length
      tab(false); tab(true)
      await pause(50)
      expect(lines(container)).not.toContain('from the first stream')
      expect(asked('/logs/list').length).toBeGreaterThan(reads)
      expect(screen.getByText('There is too much here to follow live.')).toBeTruthy()
      expect(asked('/logs/stream')).toHaveLength(2)
    })

    it('history read before the change is read again until it answers, though new lines follow', async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      const { container } = await follow()
      const answers = net.answers[`${SCOPES}/logs/list`] as Answer
      on(`${SCOPES}/logs/list`, () => status(503))
      await streams[0].end('scope_changed')
      await act(() => vi.advanceTimersByTimeAsync(1_200))
      await waitFor(() => expect(open()).toHaveLength(1))
      await streams.at(-1)!.line('n9', 'after the change')
      expect(screen.getByText('Lines may be missing here')).toBeTruthy()
      on(`${SCOPES}/logs/list`, ({ body }) => { const page = answers({ path: '', url: new URL('https://gw.test'), body }) as ReturnType<typeof world.logs>; return { ...page, rows: page.rows.map((row) => ({ ...row, line: 'corrected history' })) } })
      await act(() => vi.advanceTimersByTimeAsync(16_000))
      expect(lines(container)).toEqual(['after the change', 'corrected history'])
      expect(screen.queryByText('Lines may be missing here')).toBeNull()
    })
  })

  it('after a plain break, followed lines stay only until history answers', async () => {
    const { container } = await follow()
    let answer!: () => void
    const held = new Promise<void>((done) => { answer = done })
    const reads = net.answers[`${SCOPES}/logs/list`] as Answer
    on(`${SCOPES}/logs/list`, async (call) => { await held; return reads(call) })
    on(`${SCOPES}/logs/stream`, () => status(503))
    await streams[0].end('unavailable')
    await pause(1_200)
    expect(lines(container)).toContain('from the first stream')
    answer()
    await waitFor(() => expect(lines(container)).toEqual(['history of storefront for user']))
  })

  it('switched off, it reads history at once for what it had followed', async () => {
    await follow()
    const reads = asked('/logs/list').length
    fireEvent.click(screen.getByRole('button', { name: 'Live' }))
    await waitFor(() => expect(asked('/logs/list')).toHaveLength(reads + 1))
  })

  it('opened in a hidden tab, it waits to be seen', async () => {
    hidden.mockReturnValue(true as never)
    const { container } = render(wrap(client(), app('logs')))
    await settled(container)
    expect(streams).toHaveLength(0)
  })

  it.each([
    ['another app', () => { thing = 'scratch'; return <ThingScopeRoute project="shop" env="production" thing="scratch" feature="logs" /> }, 'history of scratch for user'],
    ['the whole project', () => project('logs'), 'history of env for user'],
    ['another person', () => { net.who = ['https://gw.test', 'org', 'someone-else']; return app('logs') }, /^history of .* for someone-else$/],
    ['another organization', () => { net.who = ['https://gw.test', 'org-2', 'user-2']; return app('logs') }, /^history of .* for user-2$/],
  ] as const)('moving to %s closes the stream and shows none of the lines before', async (_, next, history) => {
    const { show: go, container } = await follow()
    const before = streams[0]
    go(next())
    await screen.findByText(history)
    await waitFor(() => expect(open()).toHaveLength(1))
    expect(before.call.signal!.aborted).toBe(true)
    // Late words of the closed stream, and the new stream's own.
    await before.line('n2', 'late from the first stream')
    await open()[0].line('n3', 'from the second stream')
    const now = lines(container)
    expect(now).toContain('from the second stream')
    expect(now.filter((text) => text?.includes('first stream'))).toEqual([])
    expect(now).toHaveLength(2)
  })

  it('a caller who may not follow is told so, and not asked for again', async () => {
    on(`${SCOPES}/logs/stream`, () => status(403))
    render(wrap(client(), app('logs')))
    expect(await screen.findByText('New lines can’t be followed here.')).toBeTruthy()
    const asks = asked('/logs/stream').length
    await new Promise((done) => setTimeout(done, 1200))
    expect(asked('/logs/stream')).toHaveLength(asks)
    expect(lines(document.body)).toHaveLength(1)
  })

  it('losing access mid-stream drops what was followed and ends it', async () => {
    const { container } = await follow()
    on(`${SCOPES}/logs/list`, () => status(403))
    await streams[0].end('access_lost')
    await screen.findByText('You can’t read logs here.')
    expect(lines(container)).toEqual([])
    expect(open()).toHaveLength(0)
  })

  const busy = (code: unknown, seconds: string) => new Response(JSON.stringify({ code, error: 'Words that do not matter.' }), { status: 429, headers: { 'Retry-After': seconds } })
  const pressed = () => screen.getByRole('button', { name: 'Live' }).getAttribute('aria-pressed')

  it('too many streams: waits the time the gateway names, then stops after two more tries', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    on(`${SCOPES}/logs/stream`, () => busy('too_many_streams', '20'))
    render(wrap(client(), app('logs')))
    expect(await screen.findByText(/Too many live logs are open/)).toBeTruthy()
    const tries = () => asked('/logs/stream').length
    const first = tries()
    await act(() => vi.advanceTimersByTimeAsync(18_000))
    expect(tries()).toBe(first)
    await act(() => vi.advanceTimersByTimeAsync(3_000))
    expect(tries()).toBe(first + 1)
    await act(() => vi.advanceTimersByTimeAsync(21_000))
    expect(tries()).toBe(first + 2)
    await act(() => vi.advanceTimersByTimeAsync(120_000))
    expect(tries()).toBe(first + 2)
    expect(screen.getByText(/Too many live logs are open/)).toBeTruthy()
  })

  it.each([['history_busy'], ['something_new'], [undefined]])('a busy reader (code %s) is an ordinary retry that never gives up', async (code) => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const opens = net.answers[`${SCOPES}/logs/stream`] as Answer
    on(`${SCOPES}/logs/stream`, () => busy(code, '2'))
    render(wrap(client(), app('logs')))
    expect(await screen.findByText('Reconnecting')).toBeTruthy()
    expect(screen.queryByText(/Too many live logs/)).toBeNull()
    expect(pressed()).toBe('true')
    // 2, 2, 4, 8, 16, then every 30 seconds.
    const tries = () => asked('/logs/stream').length
    await act(() => vi.advanceTimersByTimeAsync(33_000))
    expect(tries()).toBe(6)
    await act(() => vi.advanceTimersByTimeAsync(300_000))
    expect(tries()).toBeGreaterThanOrEqual(15)
    expect(tries()).toBeLessThanOrEqual(17)
    on(`${SCOPES}/logs/stream`, opens)
    await act(() => vi.advanceTimersByTimeAsync(31_000))
    await waitFor(() => expect(open()).toHaveLength(1))
    await streams[0].line('n1', 'at last')
    expect(screen.queryByText('Reconnecting')).toBeNull()
    expect(screen.getByText('at last')).toBeTruthy()
  })

  it.each([
    [400, 'New lines can’t be followed here.'],
    [422, 'There is too much here to follow live.'],
  ])('a %i will not clear: it stops and says why', async (code, words) => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    on(`${SCOPES}/logs/stream`, () => status(code))
    render(wrap(client(), app('logs')))
    expect(await screen.findByText(words)).toBeTruthy()
    expect(pressed()).toBe('false')
    const tries = asked('/logs/stream').length
    await act(() => vi.advanceTimersByTimeAsync(120_000))
    expect(asked('/logs/stream')).toHaveLength(tries)
  })

  it('a search the gateway will not follow is named as the reason', async () => {
    on(`${SCOPES}/logs/stream`, ({ body }) => (body.search ? status(400) : new Promise(() => {})))
    render(wrap(client(), app('logs')))
    fireEvent.change(await screen.findByPlaceholderText('Search lines'), { target: { value: 'mug' } })
    expect(await screen.findByText('This search can’t be followed live. Try another one.')).toBeTruthy()
  })

  it('a failing gateway is said to be reconnecting, with Live still on', async () => {
    on(`${SCOPES}/logs/stream`, () => status(500))
    render(wrap(client(), app('logs')))
    expect(await screen.findByText('Reconnecting')).toBeTruthy()
    expect(pressed()).toBe('true')
  })

  it('the search box takes what the gateway does: 256 bytes, never half a character', async () => {
    render(wrap(client(), app('logs')))
    const box = await screen.findByPlaceholderText<HTMLInputElement>('Search lines')
    const typed = (value: string) => { fireEvent.change(box, { target: { value } }); return box.value }
    expect(typed('a'.repeat(300))).toBe('a'.repeat(256))
    expect(typed('é'.repeat(200))).toBe('é'.repeat(128))
    expect(typed('a' + '😀'.repeat(100))).toBe('a' + '😀'.repeat(63))
  })

  it.each(['gap', 'unavailable'])('streams that open and end (%s) are asked for less and less often, and history no oftener', async (reason) => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const text = 'event: checkpoint\ndata: {"resume":"t"}\n\n' + (reason === 'gap' ? 'event: gap\ndata: {"reason":"resync"}\n\n' : `event: end\ndata: {"reason":"${reason}"}\n\n`)
    on(`${SCOPES}/logs/stream`, () => new Response(text, { status: 200 }))
    render(wrap(client(), app('logs')))
    await waitFor(() => expect(asked('/logs/stream')).toHaveLength(1))
    await act(() => vi.advanceTimersByTimeAsync(120_000))
    // 1, 2, 4, 8, 16, 30, 30, 30.
    const streamed = asked('/logs/stream').length
    expect(streamed).toBeGreaterThanOrEqual(8)
    expect(streamed).toBeLessThanOrEqual(9)
    expect(asked('/logs/list').length).toBeLessThanOrEqual(streamed)
  })

  it('a stream that lasted 30 seconds starts the waits over', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const opens = net.answers[`${SCOPES}/logs/stream`] as Answer
    on(`${SCOPES}/logs/stream`, () => status(500))
    render(wrap(client(), app('logs')))
    await waitFor(() => expect(asked('/logs/stream')).toHaveLength(1))
    await act(() => vi.advanceTimersByTimeAsync(16_000))
    on(`${SCOPES}/logs/stream`, opens)
    await act(() => vi.advanceTimersByTimeAsync(17_000))
    await waitFor(() => expect(open()).toHaveLength(1))
    await streams[0].line('n1', 'steady')
    await act(() => vi.advanceTimersByTimeAsync(31_000))
    await streams[0].end('unavailable')
    await act(() => vi.advanceTimersByTimeAsync(1_100))
    expect(streams).toHaveLength(2)
  })

  it('marks where lines were let go at the limit', async () => {
    const { container } = await follow()
    expect(container.querySelector('.dp-cut')).toBeNull()
    await streams[0].many(1_200)
    const all = [...container.querySelectorAll('.dp-line-text, .dp-cut')].map((el) => el.textContent)
    expect(all).toHaveLength(1_002)
    expect(all.slice(-3)).toEqual(['line 200', 'Lines left out', 'history of storefront for user'])
    // New lines keep coming: the mark stays.
    await streams[0].line('n2', 'newest')
    expect(lines(container)[0]).toBe('newest')
    expect(screen.getByText('Lines left out')).toBeTruthy()
  })
})

describe('old readings say when they are from', () => {
  const READ = /Last read \d\d:\d\d/i
  const later = async (ms: number) => { await act(() => vi.advanceTimersByTimeAsync(ms)) }
  const fails = () => { for (const path of ['logs/list', 'logs/count', 'metrics/series', 'activity/list', 'usage/list']) on(`${SCOPES}/${path}`, () => status(503)) }
  const meta = (slice: string) => screen.getByTestId(slice).querySelector('.dp-panel-meta')?.textContent
  beforeEach(() => { vi.useFakeTimers({ shouldAdvanceTime: true }) })

  it('an app page: not "last hour", not "Now"', async () => {
    const { container } = show(app())
    await settled(container)
    await later(61_000)
    expect(meta('slice-logs')).toBe('3,140 of 48,210 lines in acme, last hour')
    expect(container.querySelector('.dp-chart-now')!.textContent).toBe('Now')
    fails()
    await later(125_000)
    expect(meta('slice-logs')).toMatch(/^3,140 of 48,210 lines in acme, last read \d\d:\d\d$/)
    for (const slice of ['slice-logs', 'slice-metrics']) expect(screen.getByTestId(slice).textContent).not.toMatch(/last hour|last 24 hours/)
    expect(meta('slice-metrics')).toMatch(/^Requests a minute, last read \d\d:\d\d, both copies$/)
    expect(container.querySelector('.dp-chart-now')!.textContent).toMatch(READ)
  })

  it('an hour with no lines', async () => {
    on(`${SCOPES}/logs/list`, ({ body }) => ({ ...world.logs('busy', echoOf(body)), rows: [] }))
    const { container } = show(app())
    await settled(container)
    expect(screen.getByText(/^No lines in the last hour\./)).toBeTruthy()
    fails()
    await later(65_000)
    expect(screen.getByText(/^No lines\. Last read \d\d:\d\d\./)).toBeTruthy()
  })

  it('a sandbox page, whose readings are called now', async () => {
    thing = 'scratch'
    const { container } = show(<ThingScopeRoute project="shop" env="production" thing="scratch" />)
    await settled(container)
    expect(meta('slice-metrics')).toBe('Now')
    fails()
    await later(125_000)
    expect(meta('slice-metrics')).toMatch(READ)
    on(`${SCOPES}/metrics/series`, ({ body }) => world.metrics('busy', echoOf(body)))
    await later(61_000)
    expect(meta('slice-metrics')).toBe('Now')
  })

  it('the project page and the full pages', async () => {
    const { container } = show(project())
    await settled(container)
    expect(screen.getByText('8,430 lines last hour')).toBeTruthy()
    expect(screen.getByText(/^\d+\+? today$/)).toBeTruthy()
    fails()
    await later(125_000)
    expect(screen.getByText(/^8,430 lines, last read \d\d:\d\d$/)).toBeTruthy()
    expect(screen.queryByText(/^\d+\+? today$/)).toBeNull()
  })

  it.each([['metrics', 'slice-metrics'], ['logs', 'slice-logs']])('the full %s page', async (feature, slice) => {
    on(`${SCOPES}/logs/stream`, () => status(403))
    const { container } = show(app(feature))
    await settled(container)
    expect(meta(slice)).toBeUndefined()
    fails()
    await later(125_000)
    expect(meta(slice)).toMatch(READ)
    if (feature === 'logs') expect(container.querySelector('.dp-trail-unit')!.textContent).toMatch(/^lines, last read/)
  })
})

describe('what a caller may not know', () => {
  const nothing = (extra: object) => on(`${SCOPES}/usage/list`, ({ body }) => ({ ...world.usage('busy', echoOf(body)), usage: null, ...extra }))
  it('only someone who may see every machine is told nothing was billed', async () => {
    nothing({ full_view: true })
    show(project())
    expect(await screen.findByText('Nothing billed')).toBeTruthy()
    cleanup()
    show(project('usage'))
    expect(await screen.findByText('Nothing billed here this month.')).toBeTruthy()
  })

  it.each([['may not', { full_view: false }], ['has an older gateway', { full_view: undefined }]])('someone who %s gets words that hold either way', async (_, extra) => {
    nothing(extra)
    show(project())
    expect(await screen.findByText('No charges to show')).toBeTruthy()
    cleanup()
    show(project('usage'))
    expect(await screen.findByText('No charges to show this month.')).toBeTruthy()
    expect(document.body.textContent).not.toMatch(/billed|hidden|private|withheld|shown to you/i)
  })
})

describe('metrics cut short', () => {
  const cut = (truncated: boolean) => on(`${SCOPES}/metrics/series`, ({ body }) => ({ ...world.metrics('busy', echoOf(body)), truncated }))
  it('says the totals are low wherever they are drawn', async () => {
    cut(true)
    show(project('metrics'))
    expect(await screen.findByText('Some apps are left out, so these totals are low.')).toBeTruthy()
    cleanup()
    show(app())
    expect(await screen.findByText('Some readings are left out, so these totals are low.')).toBeTruthy()
    cleanup()
    cut(false)
    const { container } = show(app())
    await settled(container)
    expect(screen.queryByText(/left out/)).toBeNull()
  })
})
