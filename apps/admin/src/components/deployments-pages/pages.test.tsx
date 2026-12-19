// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DeploymentsAnswered, DeploymentsPages, DeploymentsPersonal, DeploymentsSettled } from '@/lib/hosting-redesign'
import routes from '../../routeTree.gen.ts?raw'
import * as world from './test-world'

const state = vi.hoisted(() => ({
  world: 'busy' as 'lone' | 'busy',
  role: 'owner' as 'owner' | 'member',
  thing: 'storefront' as 'storefront' | 'scratch',
  path: '/',
  search: {} as Record<string, unknown>,
  navigate: vi.fn(),
  place: true,
  projects: [{ id: 'p1', slug: 'shop', name: 'shop' }] as { id: string; slug: string; name: string }[],
  logQueries: [] as Record<string, unknown>[],
  countQueries: [] as Record<string, unknown>[],
  streams: [] as { query: Record<string, unknown>; send: (lines: unknown[]) => void; end: (reason: string) => void; fail: (error: Error) => void; signal: AbortSignal }[],
  retention: 7,
  empty: false,
  extra: [] as import('@/server/hosting-deployments').DeploymentCard[],
  reads: [] as string[],
  lists: { pins: [], recents: [] } as import('@/server/hosting-deployments').ServerPlaces,
  writes: [] as string[],
  answer: (() => 'ok') as () => 'ok' | 'full' | 'gone' | Promise<never>,
  toast: vi.fn(),
}))
vi.mock('@everstack/ui/components', async (original) => ({ ...(await original<object>()), toast: { error: state.toast } }))

vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  Link: ({ to, search, children, className, ...rest }: { to: string; search?: Record<string, unknown>; children: ReactNode; className?: string }) => <a href={to} data-range={search?.range as string} className={className} {...rest}>{children}</a>,
  DefaultGlobalNotFound: () => <p data-testid="not-found">Not found</p>,
  useLocation: () => ({ pathname: state.path, search: state.search }),
  useNavigate: () => state.navigate,
}))
vi.mock('@/hooks/use-hosting-capabilities', async (original) => ({ ...(await original<object>()), useHostingIdentity: () => ['api', 'org', 'user'] as const }))
vi.mock('@/lib/api-url', async (original) => ({ ...(await original<object>()), getApiBaseUrl: () => 'api' }))
vi.mock('@/lib/active-org', async (original) => ({ ...(await original<object>()), getActiveOrgId: () => 'org' }))
vi.mock('@/hooks/auth/use-auth', () => ({ useSession: () => ({ data: { user: { organizations: [{ id: 'org', name: 'acme', slug: 'acme' }] } } }) }))
vi.mock('@/hooks/deployments/use-sandbox', () => ({
  useSandboxInstance: () => ({ data: { config: { cpuLimit: 2, memoryMb: 4096 } } }),
  useSandboxMachines: () => ({ data: { sizes: [{ id: 'small', cpu: 1, memoryMb: 2048 }, { id: 'medium', cpu: 2, memoryMb: 4096 }, { id: 'large', cpu: 4, memoryMb: 8192 }] } }),
}))
vi.mock('@/components/deployments/sandbox/deployments/use-deployments', () => ({
  useDeployments: (id: string) => ({ app: id ? { domain: 'shop.example.dev', url: 'https://shop.example.dev' } : undefined }),
}))
vi.mock('@/components/deployments/sandbox/events-list', () => ({
  useActivityEvents: () => ({ events: [], isLoading: false, error: null }),
  isFailure: () => false,
  eventLabel: () => 'Started',
}))
vi.mock('@/hooks/deployments/use-sandbox-log-history', () => ({
  fetchSandboxLogHistory: async () => ({ rows: [{ id: 'x1', ts: world.ago(3), level: 'info', stream: 'stdout', line: 'Listening on :8080' }] }),
}))
vi.mock('@/components/hosting/use-projects', () => ({
  useProjectCapabilities: () => ({ data: { redesign: true, enabled: true, write: state.role === 'owner', production: state.role === 'owner', place: state.role === 'owner' && state.place } }),
  useProjects: () => ({ data: state.projects }),
  productionQuery: (_: unknown, slug: string) => ({ queryKey: ['production', slug], enabled: !!slug, queryFn: async () => world.environment() }),
}))
vi.mock('@/components/hosting/app-card', () => ({ ReleaseImage: () => <img alt="" data-preview /> }))
vi.mock('@/components/hosting/start-palette', () => ({ StartPalette: ({ environment }: { environment?: { project: { name: string } } }) => <p>Add to {environment?.project.name}</p>, useStartPalette: () => ({ open: vi.fn(), toggle: vi.fn(), dialog: null }) }))
vi.mock('@/components/hosting/start-github', () => ({ useInstallations: () => ({ list: { data: [] } }), useRepositories: () => ({ data: { repositories: [] } }) }))
vi.mock('@/hooks/auth/use-my-access', () => ({ useMyAccess: () => ({ isSuccess: true, data: { enforced: false, unavailable: false, permissions: [] } }) }))
vi.mock('@/server/hosting-deployments', async (original) => ({
  ...(await original<typeof import('@/server/hosting-deployments')>()),
  deploymentsOverview: async () => { const o = world.overview(state.world); return { ...o, cards: [...o.cards, ...state.extra] } },
  deploymentsPlaces: async () => state.lists,
  writePlace: async (_: AbortSignal, write: string, kind: string, id: string, person: string) => {
    state.writes.push(`${write} ${kind}/${id} for ${person}`)
    return state.answer()
  },
}))
vi.mock('@/server/hosting-scopes', async (original) => {
  const real = await original<typeof import('@/server/hosting-scopes')>()
  type Ref = { project: string; env?: string; kind?: string; id?: string }
  type Echo = import('@/server/hosting-scopes').ScopeEcho
  const read = (what: string) => state.reads.push(what)
  return {
    ...real,
    resolveScope: async (_: AbortSignal, ref: Ref) => {
      read(`resolve:${ref.kind ?? ''}`)
      if (ref.project !== 'shop' || (ref.env && ref.env !== 'production' && ref.env !== 'e1')) throw new real.ScopeNotFoundError()
      if (!ref.kind) return world.resolved('environment', state.role)
      const thing = world.THINGS[state.thing]
      if (ref.kind !== thing.kind || (ref.id !== thing.id && ref.id !== thing.slug)) throw new real.ScopeNotFoundError()
      return world.resolved('resource', state.role, state.thing)
    },
    scopeLogs: async (_: AbortSignal, __: Ref, echo: Echo, query: Record<string, unknown>) => {
      read('logs')
      state.logQueries.push(query)
      return { ...world.logs(state.world, echo), ...(state.empty ? { rows: [] } : {}), retention_days: state.retention }
    },
    scopeLogCounts: async (_: AbortSignal, __: Ref, echo: Echo, query: Record<string, unknown>) => { state.countQueries.push(query); return world.counts(state.world, echo) },
    scopeLogStream: (signal: AbortSignal, _: Echo, query: Record<string, unknown>, onBatch: (lines: never[]) => void) =>
      new Promise((resolve, reject) => {
        signal.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')))
        state.streams.push({ query, signal, send: (lines) => onBatch(lines as never[]), end: resolve, fail: reject })
      }),
    scopeActivity: async (_: AbortSignal, __: Ref, echo: Echo) => world.activity(state.world, echo),
    scopeMetrics: async (_: AbortSignal, __: Ref, echo: Echo) => world.metrics(state.world, echo),
    scopeUsage: async (_: AbortSignal, __: Ref, echo: Echo) => world.usage(state.world, echo),
  }
})

const { HostingScope, useScopeCrumbs } = await import('@/components/layout/shell/hosting-scope')
const { ScopeReadError } = await import('@/server/hosting-scopes')
const { ProjectScopeRoute, ThingScopeRoute, UnplacedRoute } = await import('./pages')
const { DeployCard } = await import('@/components/deployments-live/deployments-live')

beforeEach(() => {
  state.world = 'busy'
  state.role = 'owner'
  state.thing = 'storefront'
  state.path = '/'
  state.reads = []
  Object.assign(state, {
    search: {}, place: true, projects: [{ id: 'p1', slug: 'shop', name: 'shop' }], logQueries: [], countQueries: [], streams: [], retention: 7, empty: false, extra: [], lists: { pins: [], recents: [] }, writes: [], answer: () => 'ok',
  })
  state.navigate.mockReset()
  state.toast.mockReset()
  const stored = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => stored.get(key) ?? null,
    setItem: (key: string, value: string) => stored.set(key, value),
    removeItem: (key: string) => stored.delete(key),
  })
})
afterEach(() => { cleanup(); vi.unstubAllGlobals() })

function show(page: ReactNode, { on = true, answered = true, settled = true, personal = false, held = undefined as unknown } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (held) client.setQueryData(['hosting-capabilities', 'api', 'org', 'user'], held)
  return render(
    <QueryClientProvider client={client}>
      <DeploymentsPages value={on}><DeploymentsSettled value={settled}><DeploymentsAnswered value={answered}><DeploymentsPersonal value={personal}>{page}</DeploymentsPersonal></DeploymentsAnswered></DeploymentsSettled></DeploymentsPages>
    </QueryClientProvider>,
  )
}

const charts = (root: HTMLElement) => root.querySelectorAll('[data-testid="metrics-chart"]')

/** Exactly the screens this build ships, each with the busiest sample and its number of charts. */
const SCREENS: [string, () => ReactNode, string, number][] = [
  ['project', () => <ProjectScopeRoute project="shop" env="production" />, 'project-page', 0],
  ['project logs', () => <ProjectScopeRoute project="shop" env="production" feature="logs" />, 'project-feature', 0],
  ['project metrics', () => <ProjectScopeRoute project="shop" env="production" feature="metrics" />, 'project-feature', 1],
  ['app', () => <ThingScopeRoute project="shop" env="production" thing="storefront" />, 'thing-page', 1],
  ['app logs', () => <ThingScopeRoute project="shop" env="production" thing="storefront" feature="logs" />, 'thing-page', 0],
  ['app metrics', () => <ThingScopeRoute project="shop" env="production" thing="storefront" feature="metrics" />, 'thing-page', 1],
  ['unplaced app', () => <UnplacedRoute kind="app" id="sb-loose" />, 'thing-page', 0],
]

describe('one chart per screen', () => {
  it.each(SCREENS)('%s draws its one chart or none, and none inside a card', async (_, page, testId, count) => {
    const { container } = show(page())
    await screen.findByTestId(testId)
    // Let every slice settle before counting.
    await waitFor(() => expect(container.querySelector('[aria-busy="true"]')).toBeNull())
    expect(charts(container)).toHaveLength(count)
    for (const card of container.querySelectorAll('[data-testid="deploy-card"]')) expect(charts(card as HTMLElement)).toHaveLength(0)
  })

  it('the app page draws its one chart; a sandbox page draws numbers only', async () => {
    const app = show(<ThingScopeRoute project="shop" env="production" thing="storefront" />)
    await waitFor(() => expect(charts(app.container)).toHaveLength(1))
    cleanup()
    state.thing = 'scratch'
    const sandbox = show(<ThingScopeRoute project="shop" env="production" thing="scratch" />)
    const metrics = await screen.findByTestId('slice-metrics')
    await waitFor(() => expect(within(metrics).getByText('CPU')).toBeTruthy())
    expect(charts(sandbox.container)).toHaveLength(0)
  })

  it('a deploy card never carries a chart', () => {
    const card = world.overview('busy').cards[0]
    const { container } = show(<DeployCard card={card} now={world.NOW} />)
    expect(charts(container)).toHaveLength(0)
  })
})

describe('without the capability', () => {
  it.each(SCREENS)('%s is the unknown-path page, and reads nothing', (_, page) => {
    show(page(), { on: false })
    expect(screen.getByTestId('not-found')).toBeTruthy()
    expect(state.reads).toEqual([])
  })

  it.each(SCREENS)('%s waits instead of guessing before the first answer, and never says so', async (_, page) => {
    vi.useFakeTimers()
    show(page(), { on: false, answered: false, settled: false })
    await act(async () => { await vi.advanceTimersByTimeAsync(10_000) })
    vi.useRealTimers()
    expect(screen.queryByTestId('not-found')).toBeNull()
    expect(screen.queryByText(/Still waiting/)).toBeNull()
    expect(state.reads).toEqual([])
  })

  it.each(SCREENS)('%s is the unknown-path page after a failed read, for a person never known to have it', (_, page) => {
    localStorage.setItem('deployments-nav-seen:' + JSON.stringify(['api', 'org', 'someone-else']), '1')
    show(page(), { on: false, answered: false })
    expect(screen.getByTestId('not-found')).toBeTruthy()
    expect(state.reads).toEqual([])
  })

  it.each(SCREENS)('%s waits after a failed read, for a person known to have the nav', (_, page) => {
    localStorage.setItem('deployments-nav-seen:' + JSON.stringify(['api', 'org', 'user']), '1')
    show(page(), { on: false, answered: false })
    expect(screen.queryByTestId('not-found')).toBeNull()
    expect(state.reads).toEqual([])
  })

  const held = (...on: string[]) => ({ redesign: true, enabled: true, feature: (name: string) => on.includes(name) })
  it.each([
    ['the pages', held('deployments_nav')], ['the nav', held('deployments_pages')], ['everything', { redesign: false, enabled: false, feature: () => false }],
  ])('a confirmed off for %s stays not found through a failed read', (_, value) => {
    show(<ProjectScopeRoute project="shop" env="production" />, { on: false, answered: false, held: value })
    expect(screen.getByTestId('not-found')).toBeTruthy()
  })

  it('a held on that a new read has not confirmed waits', () => {
    show(<ProjectScopeRoute project="shop" env="production" />, { on: false, answered: false, held: held('deployments_nav', 'deployments_pages') })
    expect(screen.queryByTestId('not-found')).toBeNull()
    expect(state.reads).toEqual([])
  })
})

describe('scope', () => {
  it('a foreign or missing project is one 404', async () => {
    show(<ProjectScopeRoute project="someone-else" env="production" />)
    expect(await screen.findByTestId('not-found')).toBeTruthy()
  })

  it('an unknown feature is a 404 without a read', () => {
    show(<ProjectScopeRoute project="shop" env="production" feature="billing" />)
    expect(screen.getByTestId('not-found')).toBeTruthy()
    expect(state.reads).toEqual([])
  })

  it('a bare thing slug is tried per kind, then moved to its canonical path', async () => {
    state.thing = 'scratch'
    state.path = '/deployments/projects/shop/e1/services/sb-scratch'
    show(<ThingScopeRoute project="shop" env="e1" thing="sb-scratch" />)
    await screen.findByTestId('thing-page')
    expect(state.reads.filter((r) => r.startsWith('resolve:'))).toEqual(['resolve:app', 'resolve:worker', 'resolve:sandbox'])
    await waitFor(() => expect(state.navigate).toHaveBeenCalledWith(expect.objectContaining({ to: '/deployments/projects/shop/production/services/scratch', replace: true })))
  })

  it('an unplaced thing must be on the caller\u2019s overview, in no project', async () => {
    show(<UnplacedRoute kind="app" id="sb-store" />)
    expect(await screen.findByTestId('not-found')).toBeTruthy()
  })

  it('an unplaced page says so and reads only its own machine', async () => {
    show(<UnplacedRoute kind="app" id="sb-loose" />)
    await screen.findByTestId('thing-page')
    expect(await screen.findByText('Listening on :8080')).toBeTruthy()
    expect(state.reads).toEqual([])
  })
})

describe('the thing page', () => {
  it('hides the slices with no scoped read yet', async () => {
    show(<ThingScopeRoute project="shop" env="production" thing="storefront" />)
    await screen.findByTestId('thing-page')
    for (const title of ['Traces', 'Issues', 'Alerts']) expect(screen.queryByRole('region', { name: title })).toBeNull()
    expect(screen.getByRole('region', { name: 'Logs' })).toBeTruthy()
  })

  it('a member sees the Size sheet read only, with why', async () => {
    state.role = 'member'
    show(<ThingScopeRoute project="shop" env="production" thing="storefront" />)
    await screen.findByTestId('thing-page')
    fireEvent.click(await screen.findByRole('button', { name: /Size/ }))
    const sheet = screen.getByTestId('setup-sheet')
    expect(within(sheet).getByText('Only owners and admins can change Production')).toBeTruthy()
    for (const button of within(sheet).getByRole('group', { name: 'Size' }).querySelectorAll('button')) expect((button as HTMLButtonElement).disabled).toBe(true)
    expect(within(sheet).queryByRole('link', { name: 'Change size' })).toBeNull()
  })

  it('an owner gets the existing settings page from the sheet', async () => {
    show(<ThingScopeRoute project="shop" env="production" thing="storefront" />)
    fireEvent.click(await screen.findByRole('button', { name: /Size/ }))
    expect(screen.getByRole('link', { name: 'Change size' }).getAttribute('href')).toBe('/deployments/sandboxes/sb-store/settings')
  })

  it('a failing app leads with the banner; a quiet one has none', async () => {
    show(<ThingScopeRoute project="shop" env="production" thing="storefront" />)
    expect(await screen.findByTestId('incident-banner')).toBeTruthy()
    cleanup()
    state.world = 'lone'
    show(<ThingScopeRoute project="shop" env="production" thing="storefront" />)
    await screen.findByTestId('thing-page')
    await screen.findByText(/^Live since/)
    expect(screen.queryByTestId('incident-banner')).toBeNull()
  })
})

describe('the project page', () => {
  const project = () => <ProjectScopeRoute project="shop" env="production" />
  const quiet = (i: number): import('@/server/hosting-deployments').DeploymentCard => ({
    group: 'quiet', status: 'running', thing: { kind: 'sandbox', id: `box-${i}`, name: `box-${i}`, image: 'ubuntu', project: { id: 'p1', slug: 'shop', name: 'shop' }, environment: 'Production', environment_id: 'e1' },
  })

  it('a lone quiet app says what is known of it, with no chart', async () => {
    state.world = 'lone'
    const { container } = show(project())
    const card = await screen.findByTestId('deploy-card')
    expect(within(card).getByText('No requests today')).toBeTruthy()
    await waitFor(() => expect(within(card).getByText('shop.example.dev')).toBeTruthy())
    expect(within(card).getByText('Live since')).toBeTruthy()
    expect(within(card).getByText('Medium, 2 vCPU, 4 GB')).toBeTruthy()
    expect(charts(container)).toHaveLength(0)
    expect(screen.queryByRole('button', { name: 'Show as cards' })).toBeNull()
  })

  it.each([[8, 8, 0], [9, 0, 9]])('%i quiet things are %i cards and %i names', async (things, cards, names) => {
    state.extra = Array.from({ length: things - 2 }, (_, i) => quiet(i)) // the busy world has two of its own
    const { container } = show(project())
    const group = await screen.findByRole('region', { name: 'Running quietly' })
    expect(within(group).queryAllByTestId('deploy-card')).toHaveLength(cards)
    expect(container.querySelectorAll('.dl-name-chip')).toHaveLength(names)
  })

  it('names the addresses of the apps shown here, and of no other', async () => {
    show(project())
    const label = await screen.findByText('Domains')
    expect(label.parentElement!.textContent).toBe('Domainsshop.example.dev')
  })

  it('offers Add to those who may place things, and opens the flow for this project', async () => {
    show(project())
    fireEvent.click(await screen.findByRole('button', { name: 'Add' }))
    expect(screen.getByText('Add to shop')).toBeTruthy()
    cleanup()
    state.place = false
    show(project())
    await screen.findByText('Domains')
    expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
    cleanup()
    Object.assign(state, { place: true, role: 'member' })
    show(project())
    await screen.findByText('Domains')
    expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
  })
})

describe('the star and Recent', () => {
  const ID = JSON.stringify(['api', 'org', 'user'])
  const stored = () => JSON.parse(localStorage.getItem('deployments-places:' + ID) ?? '{"pins":[],"recents":[]}') as { pins: Record<string, string>[]; recents: Record<string, string>[] }
  const PAGES: [string, () => ReactNode, string, string][] = [
    ['project', () => <ProjectScopeRoute project="shop" env="production" />, 'project/p1', 'shop'],
    ['app', () => <ThingScopeRoute project="shop" env="production" thing="storefront" />, 'app/sb-store', 'Storefront'],
  ]
  const star = (name: string) => screen.findByRole('button', { name: 'Favourite ' + name })

  it.each(PAGES)('a %s is pinned from its header in this browser, and unpinned again', async (_, page, ref, name) => {
    show(page())
    const button = await star(name)
    expect(button.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(button)
    expect(button.getAttribute('aria-pressed')).toBe('true')
    expect(stored().pins.map((p) => p.kind + '/' + p.id)).toEqual([ref])
    fireEvent.click(button)
    expect(button.getAttribute('aria-pressed')).toBe('false')
    expect(stored().pins).toEqual([])
    expect(state.writes.filter((w) => !w.startsWith('recent'))).toEqual([])
  })

  it('a project star is the project list’s own star', async () => {
    show(PAGES[0][1]())
    fireEvent.click(await star('shop'))
    expect(localStorage.getItem('hosting-favourites:' + ID)).toBe('["p1"]')
    cleanup()
    show(PAGES[0][1]())
    expect((await star('shop')).getAttribute('aria-pressed')).toBe('true')
  })

  it.each(PAGES)('a %s is pinned for the person the page shows with server lists, and a refusal is told', async (_, page, ref, name) => {
    show(page(), { personal: true })
    const button = await star(name)
    await waitFor(() => expect(state.writes).toContain(`recent ${ref} for user`))
    state.writes = []
    fireEvent.click(button)
    await waitFor(() => expect(state.writes).toEqual([`pin ${ref} for user`]))
    expect(state.toast).not.toHaveBeenCalled()
    for (const [answer, words] of [
      [() => 'full' as const, 'Pinned is full (12)'], [() => 'gone' as const, 'Couldn’t save the star. Try again.'],
      [() => Promise.reject(new Error('down')), 'Couldn’t save the star. Try again.'],
    ] as const) {
      state.toast.mockReset()
      state.answer = answer
      fireEvent.click(button)
      await waitFor(() => expect(state.toast).toHaveBeenCalledWith(words))
    }
  })

  it('shows the server’s star', async () => {
    state.lists = { pins: [{ kind: 'app', id: 'sb-store', name: 'storefront' }, { kind: 'project', id: 'p1', name: 'shop', project: { id: 'p1', slug: 'shop', name: 'shop' } }], recents: [] }
    for (const [, page, , name] of PAGES) {
      show(page(), { personal: true })
      const button = await star(name)
      await waitFor(() => expect(button.getAttribute('aria-pressed')).toBe('true'))
      cleanup()
    }
  })

  it.each([
    ['project', SCREENS[0][1], 'project', 'p1', undefined], ['project logs', SCREENS[1][1], 'project', 'p1', 'Logs'], ['project metrics', SCREENS[2][1], 'project', 'p1', 'Metrics'],
    ['app', SCREENS[3][1], 'app', 'sb-store', undefined], ['app logs', SCREENS[4][1], 'app', 'sb-store', 'Logs'],
  ] as const)('opening the %s page by its address puts it in Recent, with its word', async (_, page, kind, id, suffix) => {
    show(page())
    await waitFor(() => expect(stored().recents).toHaveLength(1))
    const [recent] = stored().recents
    expect([recent.kind, recent.id, recent.suffix]).toEqual([kind, id, suffix])
    // Both addresses: the one every gateway has, and the page that was opened.
    if (kind === 'app') expect([recent.to, recent.page]).toEqual(['/hosting/apps/sb-store', '/deployments/projects/shop/e1/services/sb-store'])
    else expect([recent.to, recent.page]).toEqual(['/hosting/shop/production', undefined])
  })

  it('opening a thing in no project counts too; a page that is not there does not', async () => {
    show(<UnplacedRoute kind="app" id="sb-loose" feature="logs" />)
    await waitFor(() => expect(stored().recents).toMatchObject([{ kind: 'app', id: 'sb-loose', suffix: 'Logs', page: '/deployments/unplaced/app/sb-loose' }]))
    cleanup()
    localStorage.removeItem('deployments-places:' + ID)
    show(<UnplacedRoute kind="app" id="sb-store" />)
    await screen.findByTestId('not-found')
    cleanup()
    show(<ProjectScopeRoute project="someone-else" env="production" />)
    await screen.findByTestId('not-found')
    expect(stored().recents).toEqual([])
  })

  it('draws no star and records nothing without the pages', () => {
    for (const [, page] of SCREENS) {
      show(page(), { on: false })
      expect(screen.queryByRole('button', { name: /^Favourite/ })).toBeNull()
      cleanup()
    }
    expect(stored().recents).toEqual([])
  })
})

describe('the crumbs', () => {
  const Crumbs = () => <nav aria-label="Crumbs">{useScopeCrumbs()?.map((c) => <div key={c.label}>{c.switcher ?? c.label}</div>)}</nav>
  const page = () => <HostingScope><Crumbs /><ProjectScopeRoute project="shop" env="production" feature="logs" /></HostingScope>

  it('name a thing in no project, then its grown feature', async () => {
    show(<HostingScope><Crumbs /><UnplacedRoute kind="app" id="sb-loose" /></HostingScope>)
    await waitFor(() => expect(screen.getByRole('navigation', { name: 'Crumbs' }).textContent).toBe('loose-api'))
    cleanup()
    show(<HostingScope><Crumbs /><UnplacedRoute kind="app" id="sb-loose" feature="logs" /></HostingScope>)
    await waitFor(() => expect(screen.getByRole('navigation', { name: 'Crumbs' }).textContent).toBe('loose-apiLogs'))
    cleanup()
    show(<HostingScope><Crumbs /><UnplacedRoute kind="app" id="nobody" /></HostingScope>)
    await screen.findByTestId('not-found')
    expect(screen.getByRole('navigation', { name: 'Crumbs' }).textContent).toBe('')
  })

  it('switch nothing while there is one project and one environment', async () => {
    show(page())
    const crumbs = await screen.findByRole('navigation', { name: 'Crumbs' })
    await waitFor(() => expect(crumbs.textContent).toBe('shopProductionLogs'))
    expect(within(crumbs).queryAllByRole('button')).toHaveLength(0)
  })

  it('switch project and environment where there is another, keeping the feature', async () => {
    state.projects = [...state.projects, { id: 'p2', slug: 'blog', name: 'blog' }]
    state.extra = [{ group: 'quiet', status: 'running', thing: { kind: 'app', id: 'sb-st', name: 'st', project: { id: 'p1', slug: 'shop', name: 'shop' }, environment: 'Staging', environment_id: 'e9' } }]
    show(page())
    const project = await screen.findByRole('button', { name: 'Switch project, shop' })
    fireEvent.keyDown(project, { key: 'Enter' })
    expect((await screen.findByRole('menuitem', { name: 'blog' })).getAttribute('href')).toBe('/deployments/projects/blog/production/logs')
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' })
    fireEvent.keyDown(await screen.findByRole('button', { name: 'Switch environment, Production' }), { key: 'Enter' })
    expect((await screen.findByRole('menuitem', { name: 'Staging' })).getAttribute('href')).toBe('/deployments/projects/shop/e9/logs')
  })
})

describe('Logs', () => {
  const full = () => <ThingScopeRoute project="shop" env="production" thing="storefront" feature="logs" />
  const span = (query: Record<string, unknown>) => Math.round((Date.now() - Date.parse(query.from as string)) / 3_600_000)

  it('asks for the hour it names, for the lines and the counts alike', async () => {
    show(full())
    expect(await screen.findByText('lines in the last hour')).toBeTruthy()
    for (const query of [...state.logQueries, ...state.countQueries]) expect(span(query)).toBe(1)
  })

  it('reads the range in the address for both, and widening keeps it', async () => {
    state.search = { range: '7d' }
    show(full())
    expect(await screen.findByText('lines in the last 7 days')).toBeTruthy()
    for (const query of [...state.logQueries, ...state.countQueries]) expect(span(query)).toBe(168)
    expect(document.querySelector('[data-widen="environment"]')!.getAttribute('data-range')).toBe('7d')
  })

  it('never names more days than the gateway keeps', async () => {
    Object.assign(state, { retention: 3, search: { range: '7d' } })
    show(full())
    expect(await screen.findByText('lines in the last 3 days')).toBeTruthy()
  })

  it('an empty hour offers a day', async () => {
    Object.assign(state, { empty: true, path: '/here' })
    show(full())
    fireEvent.click(await screen.findByRole('button', { name: 'Show the last 24 hours' }))
    expect(state.navigate).toHaveBeenCalledWith({ to: '/here', search: { range: '24h' }, replace: true })
  })

  const live = (id: string, line: string) => ({ id, ts: new Date().toISOString(), sandbox_id: 'sb-store', source: 'app', stream: 'stdout', level: 'info', line, kind: 'app', resource_id: 'sb-store' })

  it('follows new lines on the full page only, each line once, and lets go when switched off or closed', async () => {
    const { unmount } = show(<ThingScopeRoute project="shop" env="production" thing="storefront" />)
    await screen.findByTestId('slice-logs')
    expect(state.streams).toHaveLength(0)
    unmount()
    const page = show(full())
    await waitFor(() => expect(state.streams).toHaveLength(1))
    act(() => state.streams[0].send([live('n1', 'fresh line'), live('l0', 'already read')]))
    act(() => state.streams[0].send([live('n1', 'fresh line')]))
    expect(await screen.findAllByText('fresh line')).toHaveLength(1)
    fireEvent.click(screen.getByRole('button', { name: 'Live' }))
    expect(state.streams[0].signal.aborted).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: 'Live' }))
    await waitFor(() => expect(state.streams).toHaveLength(2))
    page.unmount()
    expect(state.streams[1].signal.aborted).toBe(true)
  })

  it('a hidden tab holds no stream, and opens a new one when shown', async () => {
    show(full())
    await waitFor(() => expect(state.streams).toHaveLength(1))
    act(() => state.streams[0].send([]))
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    act(() => void document.dispatchEvent(new Event('visibilitychange')))
    expect(state.streams[0].signal.aborted).toBe(true)
    hidden.mockReturnValue(false)
    act(() => void document.dispatchEvent(new Event('visibilitychange')))
    await waitFor(() => expect(state.streams).toHaveLength(2))
    expect(state.streams[1].query).toEqual({})
    hidden.mockRestore()
  })

  it('says when too many are open, stops asking, and can be tried again', async () => {
    show(full())
    await waitFor(() => expect(state.streams).toHaveLength(1))
    act(() => state.streams[0].fail(new ScopeReadError(429, undefined, 'too_many_streams')))
    expect(await screen.findByText(/Too many live logs are open/)).toBeTruthy()
    const button = screen.getByRole('button', { name: 'Live' })
    expect(button.getAttribute('aria-pressed')).toBe('false')
    fireEvent.click(button)
    await waitFor(() => expect(state.streams).toHaveLength(2))
  })

  it('drops what it followed once the caller may not read it', async () => {
    show(full())
    await waitFor(() => expect(state.streams).toHaveLength(1))
    act(() => state.streams[0].send([live('n1', 'fresh line')]))
    await screen.findByText('fresh line')
    act(() => state.streams[0].end('access_lost'))
    await waitFor(() => expect(screen.queryByText('fresh line')).toBeNull())
  })

  it('puts no project or thing name in a recorded attribute', async () => {
    const { container } = show(full())
    await screen.findByText('lines in the last hour')
    for (const el of container.querySelectorAll('*')) {
      if (el.closest('[data-ph-block]')) continue
      for (const { name, value } of el.attributes) {
        // Replay blocks every link in masked content, hrefs included.
        if (name === 'href') continue
        expect(`${name}=${value}`).not.toMatch(/storefront|shop|acme|sb-store/i)
      }
    }
  })
})

/** Every link a scoped page draws stays in its scope, except the documented exits. */
const EXITS = [
  /^\/observability\/logs$/, // widening to the instance: the only way out of the scope
  /^\/deployments\/sandboxes\/[^/]+\/(settings|network|automations|deployments\/domain)$/, // Setup rows over existing settings pages
  /^\/hosting\/apps\/[^/]+\/releases\/[^/]+$/, // the release, until release pages move under the thing (phase 3b)
  /^\/hosting\/databases\/[^/]+$/, // a quiet database's card, until databases have a thing page here
  /^https:\/\//, // Open: the app's own public address
]

/** Whether a path opens a page of this app: the generated route list is the truth. */
const ROUTES = [...routes.matchAll(/^ {6}fullPath: '([^']+)'$/gm)]
  .map(([, path]) => new RegExp('^' + path.replace(/\/$/, '').replace(/[.*+?^()[\]{}|\\]/g, '\\$&').replace(/\$[A-Za-z]+/g, '[^/]+') + '/?$'))
const opens = (href: string) => /^https:\/\//.test(href) || ROUTES.some((route) => route.test(href))

describe('link guard (runtime)', () => {
  it('knows a path with no page', () => {
    expect(opens('/deployments/projects/shop/production/services/storefront')).toBe(true)
    expect(opens('/deployments/projects/shop')).toBe(false)
    expect(opens('/hosting/apps/sb-store/release/r1')).toBe(false)
  })

  it.each([
    // Cards name the environment by id until the page moves to the slug path.
    ['project', () => <ProjectScopeRoute project="shop" env="production" />, '/deployments/projects/shop/'],
    ['app', () => <ThingScopeRoute project="shop" env="production" thing="storefront" />, '/deployments/projects/shop/production'],
    ['app logs', () => <ThingScopeRoute project="shop" env="production" thing="storefront" feature="logs" />, '/deployments/projects/shop/production'],
    ['unplaced', () => <UnplacedRoute kind="app" id="sb-loose" />, '/deployments/unplaced/app/sb-loose'],
  ] as const)('%s links stay under its scope', async (name, page, prefix) => {
    const { container } = show(page())
    await screen.findByTestId(name === 'project' ? 'project-page' : 'thing-page')
    await waitFor(() => expect(container.querySelector('[aria-busy="true"]')).toBeNull())
    for (const a of container.querySelectorAll('a')) expect(opens(a.getAttribute('href')!), a.getAttribute('href')!).toBe(true)
    if (name === 'project') {
      // The board's cards link to the things in this project only.
      for (const a of container.querySelectorAll('[data-testid="deploy-card"] a')) {
        const href = a.getAttribute('href')!
        expect(href.startsWith(prefix) || EXITS.some((re) => re.test(href)), href).toBe(true)
      }
      return
    }
    const hrefs = [...container.querySelectorAll('a')].map((a) => a.getAttribute('href')!)
    expect(hrefs.length).toBeGreaterThan(0)
    for (const href of hrefs) expect(href.startsWith(prefix) || EXITS.some((re) => re.test(href)), href).toBe(true)
  })
})
