// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DeploymentsPages, DeploymentsSettled } from '@/lib/hosting-redesign'
import * as world from './test-world'

const state = vi.hoisted(() => ({
  world: 'busy' as 'lone' | 'busy',
  role: 'owner' as 'owner' | 'member',
  thing: 'storefront' as 'storefront' | 'scratch',
  path: '/',
  navigate: vi.fn(),
  reads: [] as string[],
}))

vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  Link: ({ to, children, className, ...rest }: { to: string; children: ReactNode; className?: string }) => <a href={to} className={className} {...rest}>{children}</a>,
  DefaultGlobalNotFound: () => <p data-testid="not-found">Not found</p>,
  useLocation: () => ({ pathname: state.path, search: {} }),
  useNavigate: () => state.navigate,
}))
vi.mock('@/hooks/use-hosting-capabilities', () => ({ useHostingIdentity: () => ['api', 'org', 'user'] as const }))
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
vi.mock('@/components/hosting/use-projects', () => ({ useProjectCapabilities: () => ({ data: { write: state.role === 'owner' } }) }))
vi.mock('@/components/hosting/app-card', () => ({ ReleaseImage: () => <img alt="" data-preview /> }))
vi.mock('@/components/hosting/start-palette', () => ({ useStartPalette: () => ({ open: vi.fn(), toggle: vi.fn(), dialog: null }) }))
vi.mock('@/components/hosting/start-github', () => ({ useInstallations: () => ({ list: { data: [] } }), useRepositories: () => ({ data: { repositories: [] } }) }))
vi.mock('@/hooks/auth/use-my-access', () => ({ useMyAccess: () => ({ isSuccess: true, data: { enforced: false, unavailable: false, permissions: [] } }) }))
vi.mock('@/server/hosting-deployments', async (original) => ({
  ...(await original<typeof import('@/server/hosting-deployments')>()),
  deploymentsOverview: async () => world.overview(state.world),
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
    scopeLogs: async (_: AbortSignal, __: Ref, echo: Echo) => { read('logs'); return world.logs(state.world, echo) },
    scopeLogCounts: async (_: AbortSignal, __: Ref, echo: Echo) => world.counts(state.world, echo),
    scopeActivity: async (_: AbortSignal, __: Ref, echo: Echo) => world.activity(state.world, echo),
    scopeMetrics: async (_: AbortSignal, __: Ref, echo: Echo) => world.metrics(state.world, echo),
    scopeUsage: async (_: AbortSignal, __: Ref, echo: Echo) => world.usage(state.world, echo),
  }
})

const { ProjectScopeRoute, ThingScopeRoute, UnplacedRoute } = await import('./pages')
const { DeployCard } = await import('@/components/deployments-live/deployments-live')

beforeEach(() => {
  state.world = 'busy'
  state.role = 'owner'
  state.thing = 'storefront'
  state.path = '/'
  state.reads = []
  state.navigate.mockReset()
})
afterEach(cleanup)

function show(page: ReactNode, { on = true, settled = true } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <DeploymentsPages value={on}><DeploymentsSettled value={settled}>{page}</DeploymentsSettled></DeploymentsPages>
    </QueryClientProvider>,
  )
}

const charts = (root: HTMLElement) => root.querySelectorAll('[data-testid="metrics-chart"]')

/** Exactly the screens this build ships, each with the busiest sample. */
const SCREENS: [string, () => ReactNode, string][] = [
  ['project', () => <ProjectScopeRoute project="shop" env="production" />, 'project-page'],
  ['project logs', () => <ProjectScopeRoute project="shop" env="production" feature="logs" />, 'project-feature'],
  ['project metrics', () => <ProjectScopeRoute project="shop" env="production" feature="metrics" />, 'project-feature'],
  ['app', () => <ThingScopeRoute project="shop" env="production" thing="storefront" />, 'thing-page'],
  ['app logs', () => <ThingScopeRoute project="shop" env="production" thing="storefront" feature="logs" />, 'thing-page'],
  ['app metrics', () => <ThingScopeRoute project="shop" env="production" thing="storefront" feature="metrics" />, 'thing-page'],
  ['unplaced app', () => <UnplacedRoute kind="app" id="sb-loose" />, 'thing-page'],
]

describe('one chart per screen', () => {
  it.each(SCREENS)('%s mounts at most one MetricsChart and none inside a card', async (_, page, testId) => {
    const { container } = show(page())
    await screen.findByTestId(testId)
    // Let every slice settle before counting.
    await waitFor(() => expect(container.querySelector('[aria-busy="true"]')).toBeNull())
    expect(charts(container).length).toBeLessThanOrEqual(1)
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

  it('waits instead of guessing before the first answer', () => {
    show(<ProjectScopeRoute project="shop" env="production" />, { on: false, settled: false })
    expect(screen.queryByTestId('not-found')).toBeNull()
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

/** Every link a scoped page draws stays in its scope, except the documented exits. */
const EXITS = [
  /^\/observability\/logs$/, // widening to the instance: the only way out of the scope
  /^\/deployments\/sandboxes\/[^/]+\/(settings|network|automations|deployments\/domain)$/, // Setup rows over existing settings pages
  /^\/hosting\/apps\/[^/]+\/releases\/[^/]+$/, // the release, until release pages move under the thing (phase 3b)
  /^https:\/\//, // Open: the app's own public address
]

describe('link guard (runtime)', () => {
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
