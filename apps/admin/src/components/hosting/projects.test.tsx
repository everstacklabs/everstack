// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { useState, type ComponentType, type ReactNode } from 'react'
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { NavigationAction } from '@/components/layout/shell/bar-menu'
import { hostingGroups } from '@/components/layout/shell/hosting-navigation'
import { HostingScope, useHostingInfo, type ProjectHint } from '@/components/layout/shell/hosting-scope'
import { hostingCommands } from '@/components/layout/shell/hosting-targets'
import { buildProducts } from '@/components/layout/shell/products'
import { setActiveOrgId } from '@/lib/active-org'
import { HostingRedesign } from '@/lib/hosting-redesign'
import { Route } from '@/routes/hosting/index'
import type { Environment, Project } from '@/server/hosting-projects'
import { PlaceResources } from './place-resources'
import { EditProject } from './project-forms'
import { emptyHosting, useDetailProject, usePublishDetail } from './project-navigation'
import { ProductionPage } from './project-overview'

const session = vi.hoisted(() => ({
  org: 'org', user: 'person', base: 'https://gateway.example.test', navigate: vi.fn(), hint: undefined as ProjectHint | undefined,
  leaving: false, hash: '',
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.base }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: session.org }], user: { id: session.user } } } }),
}))
vi.mock('@/components/hosting/hosting-overview', () => ({ HostingOverview: () => <h1>Instance overview</h1> }))
vi.mock('@tanstack/react-router', async (load) => ({
  ...await load<typeof import('@tanstack/react-router')>(),
  useRouterState: ({ select }: { select: (state: unknown) => unknown }) => select({
    isLoading: session.leaving,
    resolvedLocation: { state: { hostingProject: session.hint } },
    location: { hash: session.hash, state: { hostingProject: session.leaving ? undefined : session.hint } },
  }),
  useNavigate: () => session.navigate,
  Link: ({ children, to, params, state, hash, ...rest }: {
    to: string; children: ReactNode; params?: Record<string, string>; state?: unknown; hash?: string
  }) => <a {...rest} href={to.replace(/\$(\w+)/g, (_, key) => params?.[key] ?? '') + (hash ? '#' + hash : '')}
    data-state-hint={JSON.stringify(state)}>{children}</a>,
}))

const project: Project = { id: 'shop-id', name: 'Shop', revision: 1, slug: 'shop-2', production_id: 'prod-id' }
const production = {
  id: 'prod-id', slug: 'production', kind: 'production', project, truncated: false,
  components: [
    { id: 'web', name: 'Web', slug: 'web', sandbox_id: 'box', kind: 'app', placement: 'placed',
      app: { serving_release: '14', url: 'https://shop.example.test', targets: 1, ready: 1, healthy: true } },
    { id: 'old', name: 'Old', slug: 'old', sandbox_id: 'reused', kind: 'worker', placement: 'machine_replaced' },
    { id: 'gone', name: 'Gone', slug: 'gone', kind: 'sandbox', placement: 'missing' },
    { id: 'db', name: 'Orders', slug: 'orders', service_id: 'orders', kind: 'postgres', placement: 'placed', database_status: 'ready' },
  ],
  links: [{ component_id: 'web', service_id: 'outside', state: 'saved', outside_environment: true }],
} satisfies Environment
const inventory = {
  resources: [
    { id: 'box', kind: 'app', name: 'Web', status: 'running' },
    { id: 'jobs', kind: 'worker', name: 'Jobs', status: 'running' },
    { id: 'skip', kind: 'app', name: 'Extra', status: 'running' },
    { id: 'cache', kind: 'redis', name: 'Cache', status: 'ready' },
  ],
  suggestions: [{ repository: 'org/site', sandbox_ids: ['box', 'jobs', 'skip'] }],
}
const caps = { hosting_redesign: true, enabled: true, can_write: true, can_place: true, can_change_production: true, can_delete: true }
const json = (value: unknown, status = 200) => Response.json(value, { status })
const review = (fingerprint: string, automations: unknown[]) =>
  json({ code: 'automation_confirmation_required', fingerprint, automations }, 409)
const placed = (revision: number) => json({ component_id: 'item', revision, kind: 'app' })
const path = '/v1/hosting/projects/shop-2/environments/production'
const writes = '/v1/hosting/projects/shop-id/environments/prod-id/placements'

function Shell() {
  const info = useHostingInfo()
  return (
    <>
      <output aria-label="Context">{info?.name} {info && hostingCommands(info).map((item) => item.name).join(', ')}</output>
      {info?.switcher}
    </>
  )
}

function setup(node: ReactNode, options: {
  capabilities?: () => Response; environment?: Environment; responses?: Array<Response | Promise<Response>>
  inventory?: typeof inventory; projects?: Project[]
  permissions?: string[]
  route?: (path: string, init: RequestInit) => Response | Promise<Response> | undefined
  directory?: (query: string, signal: AbortSignal) => Response | Promise<Response>
  release?: () => Response | Promise<Response>
} = {}) {
  const calls: { path: string; signal: AbortSignal }[] = []
  const bodies: { path: string; method: string; body: unknown }[] = []
  const respond = vi.fn(async (url: string, init: RequestInit) => {
    const { pathname: p, search, searchParams } = new URL(url, session.base)
    calls.push({ path: p, signal: init.signal! })
    if (p === '/v1/hosting/projects' && searchParams.get('view') === 'services' && options.directory) {
      return options.directory(search, init.signal!)
    }
    const custom = options.route?.(p, init)
    if (custom) return custom
    if (p === '/api/access/me') return json({ enforced: true, permissions: options.permissions ?? ['sandboxes.view', 'sandboxes.read'] })
    if (p === '/v1/hosting/capabilities') return options.capabilities?.() ?? json(caps)
    if (p === '/v1/hosting/unplaced') return json(options.inventory ?? inventory)
    if (p.endsWith('ListSandboxInstances')) return json({ instances: [
      { id: 'box', labels: { framework: 'python', note: 'private' }, image: 'ubuntu:24.04' },
    ] })
    if (p === '/v1/sandbox/instances/box/app/releases/14') return options.release?.() ?? json({}, 404)
    if (init.method !== 'GET') {
      bodies.push({ path: p, method: init.method!, body: JSON.parse(String(init.body)) })
      const response = options.responses?.shift()
      if (!response) throw new Error('Unexpected write')
      return response
    }
    if (p === '/v1/hosting/projects') return json({ projects: options.projects ?? [project] })
    if (p === path) return json(options.environment ?? production)
    return json({}, 404)
  })
  vi.stubGlobal('fetch', respond)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = () => <QueryClientProvider client={client}><HostingScope><Shell />{node}</HostingScope></QueryClientProvider>
  const view = render(tree())
  return { client, calls, bodies, rerender: () => view.rerender(tree()) }
}

const Landing = Route.options.component as ComponentType & { preload?: () => Promise<unknown> }
beforeAll(async () => { await Landing.preload?.() })
const button = (name: string) => screen.getByRole('button', { name })
const click = (name: string) => fireEvent.click(button(name))
beforeEach(() => {
  session.user = 'person'
  session.org = 'org'
  session.base = 'https://gateway.example.test'
  setActiveOrgId(session.org)
  session.hint = undefined
  session.leaving = false
  session.hash = ''
  vi.spyOn(Route, 'useSearch').mockReturnValue({})
  vi.spyOn(Route, 'useNavigate').mockReturnValue(session.navigate)
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  vi.unstubAllGlobals()
  vi.useRealTimers()
  vi.restoreAllMocks()
  session.navigate.mockReset()
})

it.each([() => json({}, 404), () => json({ enabled: false })])('leaves the instance Overview in place with projects off', async (capabilities) => {
  const { calls } = setup(<Landing />, { capabilities })
  await screen.findByText('Instance overview')
  expect(calls.map((call) => call.path)).toEqual(['/api/access/me', '/v1/hosting/capabilities'])
  expect(screen.queryByText('New project')).toBeNull()
})

it.each([() => json({}, 503), () => json({ enabled: 'yes', can_write: true })])('hides changes when access is unknown', async (capabilities) => {
  const { calls } = setup(<Landing />, { capabilities })
  await screen.findByText('Couldn’t check project access.')
  expect(screen.queryByText('New project')).toBeNull()
  expect(calls).toHaveLength(2)
})

it('includes the scoped projects and unplaced entry for a reader, with no write actions', async () => {
  const { client, calls } = setup(<Landing />, { capabilities: () => json({ hosting_redesign: true, enabled: true }) })
  expect((await screen.findByRole('link', { name: /Shop/ })).getAttribute('href')).toBe('/hosting/shop-2/production')
  expect(screen.getByText('Not in a project')).toBeTruthy()
  expect(screen.queryByText('New project')).toBeNull()
  const keys = client.getQueryCache().getAll().map((q) => q.queryKey).filter(([prefix]) => String(prefix).startsWith('hosting-'))
  expect(keys.length).toBeGreaterThanOrEqual(4)
  expect(keys.every((key) => key.slice(1, 4).join('/') === [session.base, session.org, session.user].join('/'))).toBe(true)
  expect(calls.filter((call) => call.path.endsWith('ListSandboxInstances'))).toHaveLength(1)
  const marks = client.getQueryData<Map<string, object>>(['hosting-marks', session.base, session.org, session.user])
  expect(marks?.get('box')).toEqual({ framework: 'python', ubuntu: true, spec: '' })
})

it('links a push outcome from the Production feed to the exact release', async () => {
  setup(<ProductionPage slug={project.slug} />, { environment: { ...production, activity: [{
    id: 'event', occurred_at: '2026-12-16T00:00:00Z', actor_name: 'GitHub', action: 'push_served', component_name: 'Web',
    component_id: 'web', sandbox_id: 'box', release_id: '14', sha: 'aaaaaaaa', branch: 'main', attempt: 2,
  }] } })
  const activity = await screen.findByRole('region', { name: 'Production activity' })
  expect(activity.textContent).toContain('Web · Live · Attempt 2')
  expect(activity.textContent).toContain('GitHub · main · aaaaaaaa')
  const link = within(activity).getByRole('link', { name: 'Details' })
  expect(link.getAttribute('href')).toBe('/hosting/apps/box/releases/14')
  expect(JSON.parse(link.getAttribute('data-state-hint')!)).toEqual({
    hostingProject: { id: project.id, slug: project.slug, scope: JSON.stringify([session.base, session.org, session.user]) },
  })
})

it('keeps historical push activity visible without linking a replaced or moved machine', async () => {
  const event = { id: 'one', occurred_at: '2026-12-16T00:00:00Z', actor_name: 'GitHub', action: 'push_failed',
    component_name: 'Old', component_id: 'old', sandbox_id: 'reused', release_id: 'old-release', reason: 'checkout_failed' }
  setup(<ProductionPage slug={project.slug} />, { environment: { ...production, activity: [
    event, { ...event, id: 'two', component_id: 'moved', sandbox_id: 'box' },
  ] } })
  const activity = await screen.findByRole('region', { name: 'Production activity' })
  expect(activity.textContent).toContain('Deployment failed · Checkout failed')
  expect(within(activity).queryByRole('link')).toBeNull()
})

it('renders a single environment, shows partial and external links and never opens a replacement', async () => {
  const { calls } = setup(<ProductionPage slug={project.slug} />, {
    capabilities: () => json({ hosting_redesign: true, enabled: true }), environment: { ...production, truncated: true },
  })
  await screen.findByLabelText('Hosting map')
  expect(screen.getByText(/Only part of Production/)).toBeTruthy()
  expect(screen.getByText(/Old · Machine replaced/)).toBeTruthy()
  expect(screen.getByText(/Gone · Machine missing/)).toBeTruthy()
  expect(screen.getByRole('link', { name: 'outside' }).getAttribute('href')).toBe('/hosting/databases/outside')
  expect(document.querySelector('a[href*="reused"]')).toBeNull()
  expect(screen.queryByText('Add')).toBeNull()
  expect(screen.queryByLabelText('Project settings')).toBeNull()
  const chooser = screen.getByRole('button', { name: 'Switch project, Shop' })
  fireEvent.keyDown(chooser, { key: 'Enter' })
  const menu = within(await screen.findByRole('menu'))
  expect((await menu.findByRole('menuitem', { name: 'Shop' })).getAttribute('aria-current')).toBe('page')
  expect(menu.queryByText('New project')).toBeNull()
  expect(calls.filter((call) => call.path.includes('/environments/'))).toHaveLength(1)
  expect(calls.some((call) => call.path.endsWith('/app') || call.path.includes('ListSandbox'))).toBe(false)
})

it('returns focus to the desktop project switcher after clicking Close in New project', async () => {
  setup(<ProductionPage slug={project.slug} />)
  const trigger = await screen.findByRole('button', { name: 'Switch project, Shop' })
  trigger.focus()
  fireEvent.keyDown(trigger, { key: 'Enter' })
  const item = await screen.findByRole('menuitem', { name: 'New project' })
  item.focus()
  fireEvent.click(item)
  const panel = await screen.findByRole('dialog', { name: 'New project' })
  const close = within(panel).getByRole('button', { name: 'Close' })
  close.focus()
  fireEvent.click(close)
  await waitFor(() => expect(document.activeElement).toBe(trigger))
})

it('keeps New project open after the project switcher dismisses the phone drawer', async () => {
  function Drawer() {
    const [open, setOpen] = useState(true)
    const info = useHostingInfo()
    return open && <NavigationAction.Provider value={(action) => { setOpen(false); action?.() }}>
      <nav aria-label="Drawer">{info?.switcher}</nav>
    </NavigationAction.Provider>
  }
  const { bodies } = setup(<><Drawer /><ProductionPage slug={project.slug} /></>)
  const drawer = within(screen.getByRole('navigation', { name: 'Drawer' }))
  const trigger = await drawer.findByRole('button', { name: 'Switch project, Shop' })
  fireEvent.keyDown(trigger, { key: 'Enter' })
  fireEvent.click(await screen.findByRole('menuitem', { name: 'New project' }))
  await waitFor(() => expect(trigger.isConnected).toBe(false))
  const dialog = within(await screen.findByRole('dialog', { name: 'New project' }))
  expect(dialog.getByText('Empty project')).toBeTruthy()
  fireEvent.click(dialog.getByRole('button', { name: 'Close' }))
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(bodies).toHaveLength(0)
})

it('opens the database app picker with the project context for an unused database', async () => {
  const { calls, bodies } = setup(<ProductionPage slug={project.slug} />)
  await screen.findByText('Postgres, unused')
  const connect = await screen.findByRole('link', { name: 'Connect Orders' })
  expect(connect.getAttribute('href')).toBe('/hosting/databases/orders#connect')
  expect(JSON.parse(connect.getAttribute('data-state-hint')!)).toEqual({
    hostingProject: { scope: JSON.stringify([session.base, session.org, session.user]), id: project.id, slug: project.slug },
  })
  expect(screen.getByRole('link', { name: /Orders Postgres/ }).getAttribute('href')).toBe('/hosting/databases/orders')
  expect(calls.some(({ path }) => path.includes('app-services'))).toBe(false)
  expect(bodies).toHaveLength(0)
})

it('highlights a new store only once the environment reports its connection', async () => {
  const { client } = setup(<ProductionPage slug={project.slug} />)
  await screen.findByText('Postgres, unused')
  expect(document.querySelector('.stack-plate[data-added="true"]')).toBeNull()
  act(() => {
    client.setQueryData(['hosting-production', session.base, session.org, session.user, project.slug], {
      ...production, links: [{ component_id: 'web', service_id: 'orders', state: 'both' }],
    })
  })
  const variable = await screen.findByText('DATABASE_URL')
  expect(variable.closest('.stack-plate')?.getAttribute('data-added')).toBe('true')
  expect(screen.queryByText('Postgres, unused')).toBeNull()
})

it.each<{ reason: string; permissions?: Partial<typeof caps>; changes?: Partial<Environment>; caption: string }>([
  { reason: 'a read-only member', permissions: { hosting_redesign: true, enabled: true }, caption: 'Postgres, unused' },
  { reason: 'a member who cannot change production', permissions: { ...caps, can_change_production: false }, caption: 'Postgres, unused' },
  { reason: 'an incomplete snapshot', changes: { truncated: true }, caption: 'Links not loaded' },
  { reason: 'an existing link', caption: 'Postgres',
    changes: { links: [{ component_id: 'web', service_id: 'orders', state: 'both' }] } },
  { reason: 'a database in error', caption: 'Postgres, Retrying',
    changes: { components: production.components.map((item) => item.id === 'db' ? { ...item, database_status: 'error' } : item) } },
])('hides Connect for $reason', async ({ changes, permissions = caps, caption }) => {
  const environment = { ...production, ...changes }
  setup(<ProductionPage slug={project.slug} />, { capabilities: () => json(permissions), environment })
  await screen.findByText(caption)
  expect(screen.queryByText('Connect')).toBeNull()
  if (environment.truncated) {
    expect(screen.getByText(/Only part of Production/)).toBeTruthy()
    expect(screen.queryByText(/unused/)).toBeNull()
  }
})

const github = { id: '14', state: 'live', kind: 'github', repo: 'https://github.com/acme/shop.git', ref: 'main' }

it('keeps the project issue count on Overview and off the instance-wide Issues shortcut', async () => {
  const { products } = buildProducts({
    hostingRedesign: true, guardrails: false, catalog: false, customDomain: false, canManageBilling: false, badges: {},
  })
  function IssuesShortcut() {
    const info = useHostingInfo()
    const item = info?.project && hostingGroups(products, info).flatMap((group) => group.links).find((link) => link.label === 'Issues')
    return item && <a href={item.href}>{item.label} {item.count}</a>
  }
  setup(<><IssuesShortcut /><ProductionPage slug={project.slug} /></>, {
    environment: { ...production, issues: { open_count: 7 }, traffic: { partial: false, minutes: [{ requests: 12 }] } },
  })
  const shortcut = await screen.findByRole('link', { name: /^Issues/ })
  expect(shortcut.getAttribute('href')).toBe('/observability/issues')
  expect(shortcut.textContent?.trim()).toBe('Issues')
  const summary = within(screen.getByLabelText('Hosting summary'))
  expect(summary.getByText('Issues')).toBeTruthy()
  expect(summary.getByText('7')).toBeTruthy()
})

it('shows the primary release source without probing every app or caching release commands', async () => {
  const { client, calls } = setup(<ProductionPage slug={project.slug} />, {
    release: () => json({ ...github, build: 'private command', start: 'private command' }),
    environment: { ...production, components: [...production.components, {
      id: 'second', name: 'Other', slug: 'other', sandbox_id: 'other', kind: 'app', placement: 'placed',
      app: { serving_release: '20', url: 'https://other.example.test', targets: 1, ready: 1, healthy: true },
    }] },
  })
  const source = await screen.findByText('acme/shop, main')
  expect(source.closest('header')?.querySelector('svg[width="13"]')).toBeTruthy()
  expect(screen.queryByText('/hosting/shop-2/production')).toBeNull()
  expect(calls.filter((call) => /\/app\/releases\/[^/]+$/.test(call.path)).map((call) => call.path))
    .toEqual(['/v1/sandbox/instances/box/app/releases/14'])
  const cached = client.getQueryData(['hosting-caption', session.base, session.org, session.user, 'box', '14'])
  expect(cached).toMatchObject({ source: { repo: 'acme/shop', ref: 'main' } })
  expect(JSON.stringify(cached)).not.toContain('private command')
})

it.each([
  { ...github, id: 'other' }, { ...github, state: 'failed' }, { ...github, kind: 'workspace' },
  { ...github, ref: '' }, { ...github, ref: 'main?secret=test' }, { ...github, repo: 'https://private@github.com/acme/shop' }, null,
])('falls back to the verified primary domain without a usable release source (%j)', async (release) => {
  const first = production.components[0]
  const { client } = setup(<ProductionPage slug={project.slug} />, {
    release: () => release ? json(release) : json({}, 404),
    environment: { ...production, components: [{ ...first, app: { ...first.app!, verified_domain: 'store.example.test' } }] },
  })
  const title = await screen.findByRole('heading', { name: 'Shop' })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(title.nextElementSibling?.textContent).toBe('store.example.test')
})

it('shows a worker’s serving repository before its first health check', async () => {
  const { calls } = setup(<ProductionPage slug={project.slug} />, {
    release: () => json({ ...github, worker: true }),
    environment: { ...production, links: [], components: [{
      ...production.components[0], kind: 'worker', app: { serving_release: '14', pending_release: '15', targets: 1, ready: 0 },
    }] },
  })
  await screen.findByText('acme/shop, main')
  expect(calls.filter(({ path }) => path.endsWith('/releases/15'))).toHaveLength(1)
  expect(screen.getByText('Previous release still serving')).toBeTruthy()
})

it('cancels an old release read and ignores a late source after switching user', async () => {
  let resolve!: (response: Response) => void
  const pending = new Promise<Response>((done) => { resolve = done })
  const { calls, rerender } = setup(<ProductionPage slug={project.slug} />, {
    release: () => session.user === 'person' ? pending : json({}, 404),
  })
  const releases = () => calls.filter((call) => call.path.endsWith('/releases/14'))
  await waitFor(() => expect(releases()).toHaveLength(1))
  session.user = 'new'
  rerender()
  await waitFor(() => expect(releases()).toHaveLength(2))
  expect(releases()[0].signal.aborted).toBe(true)
  await act(async () => { resolve(json(github)) })
  expect(screen.queryByText('acme/shop, main')).toBeNull()
  expect(screen.getByRole('heading', { name: 'Shop' }).nextElementSibling?.textContent).toBe('shop.example.test')
})

it('shows a compact row for each database and no empty phone shelf before the first app', async () => {
  vi.stubGlobal('innerWidth', 390)
  const db = production.components[3]
  const { bodies } = setup(<ProductionPage slug={project.slug} />, {
    environment: { ...production, components: [db, {
      ...db, id: 'cache', name: 'Sessions', slug: 'sessions', service_id: 'sessions', kind: 'redis',
    }], links: [] },
  })
  await screen.findByText('2 services')
  expect(screen.getAllByText('Private, no app yet')).toHaveLength(2)
  expect(document.querySelectorAll('.stack-head .hosting-cover')).toHaveLength(0)
  expect(screen.getByRole('link', { name: /Sessions/ }).getAttribute('href')).toBe('/hosting/databases/sessions')
  expect(screen.queryByText('On its own')).toBeNull()
  fireEvent.click(screen.getByRole('button', { name: /Add to Shop/ }))
  expect(await screen.findByRole('dialog', { name: 'Add to Shop' })).toBeTruthy()
  expect(bodies).toEqual([])
})

it('omits a source line and release request when the project has no app', async () => {
  const { calls } = setup(<ProductionPage slug={project.slug} />, {
    environment: { ...production, components: [], links: [] },
  })
  expect(await screen.findByRole('dialog', { name: 'Add to Shop' })).toBeTruthy()
  click('Close')
  const title = await screen.findByRole('heading', { name: 'Shop' })
  expect(title.nextElementSibling?.textContent).toBe('No services yet')
  expect(calls.some((call) => call.path.includes('/releases/'))).toBe(false)
})

it('allows a writer to rename and create, without offering placement or deletion', async () => {
  setup(<ProductionPage slug={project.slug} />, { capabilities: () => json({ hosting_redesign: true, enabled: true, can_write: true }) })
  await screen.findByRole('heading', { name: 'Shop' })
  expect(screen.queryByText('Add')).toBeNull()
  fireEvent.keyDown(button('Project settings'), { key: 'Enter' })
  const menu = within(await screen.findByRole('menu'))
  expect(menu.getByText('Rename project')).toBeTruthy()
  expect(menu.queryByText('Remove resource')).toBeNull()
  expect(menu.queryByText('Delete project')).toBeNull()
})

it('creates once with an editable selection and resumes a partial result at the next revision', async () => {
  const { bodies } = setup(<PlaceResources canPlace onClose={() => {}} />, {
    responses: [json(project), placed(4), json({ error: 'a deployment or replica is using this machine' }, 409), placed(5)],
  })
  const extra = await screen.findByRole('checkbox', { name: /Extra/ })
  expect((extra as HTMLInputElement).checked).toBe(true)
  fireEvent.click(extra)
  fireEvent.change(screen.getByLabelText('Project name'), { target: { value: 'Shop' } })
  expect(screen.getByText(/only owners and admins/)).toBeTruthy()
  click('Create project')
  await screen.findByText(/machine is busy/)
  expect(screen.getByText('/hosting/shop-2/production')).toBeTruthy()
  expect(screen.getByText(/Added Web/)).toBeTruthy()
  expect(screen.getByText(/Still waiting to add Jobs/)).toBeTruthy()
  expect(bodies).toHaveLength(3)
  click('Retry')
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith({ to: '/hosting/$project/production', params: { project: 'shop-2' } }))
  expect(bodies.map((entry) => entry.body)).toEqual([
    { name: 'Shop' }, { sandbox_id: 'box', slug: 'web', name: 'Web', revision: 1 },
    { sandbox_id: 'jobs', slug: 'jobs', name: 'Jobs', revision: 4 },
    { sandbox_id: 'jobs', slug: 'jobs', name: 'Jobs', revision: 4 },
  ])
})

it('opens the resource picker at Add and allows Escape without placing anything', async () => {
  const { bodies } = setup(<ProductionPage slug={project.slug} />)
  const add = await screen.findByRole('button', { name: 'Add' })
  fireEvent.click(add)
  const picker = await screen.findByRole('dialog', { name: 'Add to Shop' })
  expect(picker.hasAttribute('data-ph-block')).toBe(true)
  fireEvent.click(within(picker).getByText('Add an existing one'))
  fireEvent.click(await within(picker).findByText('Jobs'))
  expect(within(picker).getByText('Worker · Jobs · jobs')).toBeTruthy()
  expect(screen.getAllByRole('dialog')).toHaveLength(1)
  fireEvent.keyDown(picker, { key: 'Escape' })
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(bodies).toEqual([])
})

it('keeps the reviewed machine when a background refresh changes the available list', async () => {
  const { client, bodies } = setup(<PlaceResources environment={production} kind="app" onClose={() => {}} />, {
    responses: [placed(2)],
  })
  await screen.findByRole('combobox')
  await act(async () => {
    client.setQueryData(['hosting-unplaced', session.base, session.org, session.user], {
      ...inventory, resources: inventory.resources.slice(1),
    })
  })
  expect((screen.getByRole('combobox') as HTMLSelectElement).value).toBe('box')
  click('Add to production')
  await waitFor(() => expect(bodies[0].body).toMatchObject({ sandbox_id: 'box' }))
})

it('uses the revision shown when the form opened after a background refresh', async () => {
  const { client, bodies } = setup(<ProductionPage slug={project.slug} />, {
    responses: [json({ error: 'project changed, reload before editing' }, 409)],
  })
  await screen.findByRole('heading', { name: 'Shop' })
  fireEvent.keyDown(button('Project settings'), { key: 'Enter' })
  fireEvent.click(within(await screen.findByRole('menu')).getByText('Rename project'))
  fireEvent.change(await screen.findByRole('textbox'), { target: { value: 'Updated' } })
  await act(async () => {
    client.setQueryData(['hosting-production', session.base, session.org, session.user, project.slug], {
      ...production, project: { ...project, name: 'Changed', revision: 12 },
    })
  })
  await screen.findByRole('heading', { name: 'Changed', hidden: true })
  click('Rename project')
  await screen.findByText(/changed elsewhere/)
  expect(bodies[0].body).toEqual({ name: 'Updated', revision: 1 })
})

it('stops a partial creation when placement permission is lost during the first request', async () => {
  let canPlace = true
  let resolve!: (response: Response) => void
  const later = new Promise<Response>((done) => { resolve = done })
  const { client, bodies } = setup(<Landing />, {
    responses: [json(project), later], capabilities: () => json({ ...caps, can_place: canPlace }),
  })
  fireEvent.click(await screen.findByRole('button', { name: 'New project' }))
  fireEvent.click(await screen.findByText('Start from something that exists'))
  fireEvent.click(await screen.findByText('org/site'))
  await screen.findByRole('checkbox', { name: /Web/ })
  fireEvent.change(screen.getByLabelText('Project name'), { target: { value: 'Shop' } })
  click('Create project')
  await waitFor(() => expect(bodies).toHaveLength(2))
  canPlace = false
  await act(async () => { await client.invalidateQueries({ queryKey: ['hosting-capabilities'] }) })
  await waitFor(() => expect(screen.queryByText('org/site · 3 apps')).toBeNull())
  await act(async () => { resolve(placed(2)) })
  await screen.findByText(/Added Web/)
  expect(screen.getByText(/Still waiting to add Jobs, Extra/)).toBeTruthy()
  expect(screen.getByText(/Ask an owner or admin/)).toBeTruthy()
  expect(screen.queryByText('Retry')).toBeNull()
  expect(bodies).toHaveLength(2)
})

it('reconciles a lost placement response before deciding whether to retry', async () => {
  const { bodies } = setup(<PlaceResources environment={production} kind="app" onClose={() => {}} />, {
    responses: [json({}, 503)],
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Add to production' }))
  await screen.findByText(/Couldn’t confirm/)
  click('Reload project')
  await screen.findByText(/Added Web/)
  click('Done')
  expect(bodies).toHaveLength(1)
})

it('never replays a previous confirmation and blocks private job data from replay and the query cache', async () => {
  const closed = vi.fn()
  const cron = { id: '1', kind: 'cron', name: '<script>private</script>', command: '<img src=x>', schedule: '0 2 * * *', sandbox_id: 'box' }
  const webhook = { id: '1', kind: 'webhook', name: 'Incoming', command: 'refresh', sandbox_id: 'peer' }
  const { bodies, client } = setup(<PlaceResources environment={production} kind="app" onClose={closed} />, {
    responses: [review('a'.repeat(64), [cron, webhook]), review('b'.repeat(64), []), placed(2)],
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Add to production' }))
  await screen.findByText(cron.command)
  expect(screen.getByText(cron.name).closest('[data-ph-block]')).toBeTruthy()
  expect(screen.getByText(webhook.command).closest('[data-ph-block]')).toBeTruthy()
  expect(document.querySelector('img[src="x"],script')).toBeNull()
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain('private')
  expect(bodies).toHaveLength(1)
  click('Confirm and add')
  await screen.findByText(/The list changed/)
  expect(screen.getByText(/no remaining jobs/)).toBeTruthy()
  expect(screen.queryByText(cron.command)).toBeNull()
  expect(bodies).toHaveLength(2)
  click('Confirm and add')
  await waitFor(() => expect(closed).toHaveBeenCalledOnce())
  const body = { revision: 1, name: 'Web', slug: 'web-2', sandbox_id: 'box' }
  expect(bodies).toEqual([body, { ...body, automation_fingerprint: 'a'.repeat(64) },
    { ...body, automation_fingerprint: 'b'.repeat(64) }].map((body) => ({ path: writes, method: 'POST', body })))
})

it('reviews linked apps on a database and discards the confirmation when cancelled', async () => {
  const close = vi.fn()
  const { bodies } = setup(<PlaceResources environment={production} kind="redis" onClose={close} />, {
    responses: [review('a'.repeat(64), [{ kind: 'linked_app', name: 'Mailer', id: 'mailer' }])],
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Add to production' }))
  expect((await screen.findByText('Mailer')).closest('[data-ph-block]')).toBeTruthy()
  click('Cancel')
  expect(close).toHaveBeenCalledOnce()
  expect(bodies).toEqual([{ path: writes, method: 'POST', body: { service_id: 'cache', revision: 1, name: 'Cache', slug: 'cache' } }])
})

it('reloads a changed revision and asks again before placing', async () => {
  const { bodies } = setup(<PlaceResources environment={production} kind="redis" onClose={() => {}} />, {
    environment: { ...production, project: { ...project, revision: 12 } },
    responses: [json({ error: 'project changed, reload before editing' }, 409), placed(13)],
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Add to production' }))
  await screen.findByText(/changed elsewhere/)
  click('Reload project')
  await screen.findByRole('button', { name: 'Add to production' })
  expect(bodies).toHaveLength(1)
  click('Add to production')
  await waitFor(() => expect(bodies[1].body).toMatchObject({ revision: 12 }))
})

it.each([
  ['Disconnect Tailscale from this machine first.', /Disconnect Tailscale/],
  ['A volume is also mounted by sandbox "other". Unmount it there first.', /Unmount it there first/],
  ['a deployment or replica is using this machine', /Wait for the deployment/],
  ['project or component limit reached', /Remove an unused project or resource/],
  ['name or resource already in use', /Choose another name/],
  ['Reduce the number or size of scheduled jobs, webhooks or linked apps before placing this resource in production.', /Reduce the number/],
] as const)('keeps the action open with a next step for %s', async (error, message) => {
  const { bodies } = setup(<PlaceResources environment={production} kind="worker" onClose={() => {}} />, {
    responses: [json({ error }, 409)],
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Add to production' }))
  expect((await screen.findByRole('alert')).textContent).toMatch(message)
  expect(button('Retry')).toBeTruthy()
  expect(bodies).toHaveLength(1)
})

it('links volume conflicts to the affected machine and keeps the shell note with the access change', async () => {
  const error = "Production apps can't use volumes yet. Unmount the volume first."
  setup(<PlaceResources environment={production} kind="worker" onClose={() => {}} />, {
    responses: [json({ error }, 409)],
  })
  const note = await screen.findByText(/only owners and admins/)
  expect(note.textContent).toMatch(/prior shell access.*way back in.*recreating the machine.*clean start/)
  click('Add to production')
  const alert = await screen.findByRole('alert')
  expect(alert.textContent).toContain(error)
  const settings = within(alert).getByRole('link', { name: /Machine storage/ })
  expect(settings.getAttribute('href')).toBe('/deployments/sandboxes/jobs/settings#storage')
  expect(settings.getAttribute('target')).toBe('_blank')
})

const linkedDatabase = { kind: 'production_database', name: '<b>Orders</b>', id: 'db-id' }
it.each(['Remove resource', 'Delete project'] as const)('reviews production databases again on %s', async (action) => {
  const remove = action === 'Remove resource'
  const close = vi.fn()
  const { bodies, client } = setup(<EditProject environment={production} action={action} onClose={close} />, {
    responses: [
      review('a'.repeat(64), [linkedDatabase]), review('b'.repeat(64), [{ ...linkedDatabase, name: 'Sessions' }]),
      review('c'.repeat(64), []), remove ? json({ ...project, revision: 2 }) : new Response(null, { status: 204 }),
    ],
  })
  if (!remove) {
    expect((button(action) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(screen.getByRole('textbox'), { target: { value: project.name } })
  }
  click(action)
  await screen.findByText(/members can open a shell.*can still reach/)
  expect(screen.getByText(linkedDatabase.name).closest('[data-ph-block]')).toBeTruthy()
  expect(document.querySelector('dialog b, [role="dialog"] b')).toBeNull()
  expect(JSON.stringify(client.getQueryCache().getAll())).not.toContain(linkedDatabase.name)
  const confirm = remove ? 'Confirm and remove' : 'Confirm and delete'
  fireEvent.submit(button(confirm).closest('form')!)
  expect(bodies).toHaveLength(1)
  click(confirm)
  await screen.findByText(/The list changed/)
  expect(screen.getByText('Sessions')).toBeTruthy()
  expect(screen.queryByText(linkedDatabase.name)).toBeNull()
  click(confirm)
  await screen.findByText(/no remaining production databases/)
  expect(bodies).toHaveLength(3)
  click(confirm)
  await waitFor(() => expect(close).toHaveBeenCalledOnce())
  const path = remove ? writes + '/web' : '/v1/hosting/projects/shop-id'
  expect(bodies).toEqual([undefined, 'a', 'b', 'c'].map((letter) => ({
    method: 'DELETE', path, body: { revision: 1, ...(letter && { automation_fingerprint: letter.repeat(64) }) },
  })))
})

it('discards the confirmation when the resource changes', async () => {
  const close = vi.fn()
  const { bodies } = setup(<EditProject environment={production} action="Remove resource" onClose={close} />, {
    responses: [review('f'.repeat(64), [linkedDatabase]), json({ ...project, revision: 2 })],
  })
  click('Remove resource')
  await screen.findByText(linkedDatabase.name)
  fireEvent.change(screen.getByRole('combobox'), { target: { value: 'old' } })
  expect(screen.queryByText(linkedDatabase.name)).toBeNull()
  click('Remove resource')
  await waitFor(() => expect(close).toHaveBeenCalledOnce())
  expect(bodies[1]).toEqual({ method: 'DELETE', path: writes + '/old', body: { revision: 1 } })
})

it.each(['org', 'base', 'user'] as const)('aborts an in-flight batch and ignores a late result after changing %s', async (field) => {
  let resolve!: (response: Response) => void
  const later = new Promise<Response>((done) => { resolve = done })
  const { calls, rerender, bodies } = setup(<PlaceResources canPlace onClose={() => {}} />, {
    responses: [json(project), later],
  })
  await screen.findByRole('checkbox', { name: /Web/ })
  fireEvent.change(screen.getByLabelText('Project name'), { target: { value: 'Private' } })
  click('Create project')
  await waitFor(() => expect(bodies).toHaveLength(2))
  const pending = calls.find((call) => call.path === writes)!
  session[field] = field === 'base' ? 'https://next.example.test' : 'next'
  rerender()
  if (field === 'org') act(() => setActiveOrgId(session.org))
  expect(pending.signal.aborted).toBe(true)
  await act(async () => { resolve(placed(2)) })
  expect(bodies).toHaveLength(2)
  expect(session.navigate).not.toHaveBeenCalled()
  expect(screen.queryByDisplayValue('Private')).toBeNull()
})

function Detail({ id }: { id: string }) {
  const project = useDetailProject('app', id)
  usePublishDetail({ ...emptyHosting, name: 'Instance', deployments: [{ id: 'other', name: 'Unrelated' }] }, project, id)
  return null
}

it('publishes only the route slug on cold entry and replaces the previous project during a switch', async () => {
  function Switch() {
    const [slug, setSlug] = useState(project.slug)
    return <><button onClick={() => setSlug('reports')}>Switch to reports</button><ProductionPage slug={slug} /></>
  }
  let finish!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finish = resolve })
  const { calls } = setup(<Switch />, {
    route: (url) => url === path.replace('shop-2', 'reports') ? pending : undefined,
  })
  const context = screen.getByLabelText('Context')
  expect(context.textContent?.trim()).toBe('shop-2')
  expect((button('Switch project, shop-2') as HTMLButtonElement).disabled).toBe(true)
  await waitFor(() => expect(context.textContent).toContain('Orders'))
  click('Switch to reports')
  await waitFor(() => expect(calls.some((call) => call.path.includes('/reports/environments/'))).toBe(true))
  expect(context.textContent?.trim()).toBe('reports')
  expect((button('Switch project, reports') as HTMLButtonElement).disabled).toBe(true)
  await act(async () => finish(json({ ...production, project: { ...project, id: 'reports-id', slug: 'reports', name: 'Reports' } })))
  await screen.findByRole('heading', { name: 'Reports' })
  expect((button('Switch project, Reports') as HTMLButtonElement).disabled).toBe(false)
})

it('keeps the project layout while verifying a scoped service hint, then discards a mismatch', async () => {
  session.hint = { scope: JSON.stringify([session.base, session.org, session.user]), slug: project.slug, id: 'previous-id' }
  let finish!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finish = resolve })
  const { calls } = setup(<Detail id="box" />, { route: (url) => url === path ? pending : undefined })
  await waitFor(() => expect(calls.some((call) => call.path === path)).toBe(true))
  const context = screen.getByLabelText('Context')
  expect(context.textContent?.trim()).toBe('shop-2')
  expect((button('Switch project, shop-2') as HTMLButtonElement).disabled).toBe(true)
  await act(async () => finish(json(production)))
  await waitFor(() => expect(context.textContent).toContain('Instance'))
  expect(screen.queryByRole('button', { name: /Switch project/ })).toBeNull()
})

it('keeps the displayed resource scoped while the next lazy route loads', async () => {
  session.hint = { scope: JSON.stringify([session.base, session.org, session.user]), slug: project.slug, id: project.id }
  const { rerender } = setup(<Detail id="box" />)
  const context = screen.getByLabelText('Context')
  await waitFor(() => expect(context.textContent).toContain('Shop'))
  session.leaving = true
  rerender()
  expect(context.textContent).toContain('Shop')
  expect(context.textContent).not.toContain('Unrelated')
})

it.each(['direct', 'matches', 'wrong-resource', 'other-user'])('resolves the project from a verified hint only (%s)', async (mode) => {
  const scope = JSON.stringify([session.base, session.org, mode === 'other-user' ? 'other' : session.user])
  if (mode !== 'direct') session.hint = { scope, slug: project.slug, id: project.id }
  const { calls } = setup(<Detail id={mode === 'wrong-resource' ? 'other' : 'box'} />)
  const context = screen.getByLabelText('Context')
  await waitFor(() => expect(context.textContent).toContain(mode === 'matches' ? 'Shop' : 'Instance'))
  expect(context.textContent?.includes('Unrelated')).toBe(mode !== 'matches')
  expect(calls.filter((entry) => entry.path.includes('/environments/'))).toHaveLength(['matches', 'wrong-resource'].includes(mode) ? 1 : 0)
})

it('opens just one palette with New project, skips unavailable choices on Enter and goes back in the panel', async () => {
  const { bodies } = setup(<Landing />)
  await screen.findByRole('link', { name: /Shop/ })
  fireEvent.click(screen.getByRole('button', { name: 'New project' }))
  const panel = await screen.findByRole('dialog', { name: 'New project' })
  const search = within(panel).getByRole('textbox')
  for (const title of ['Docker image', 'Docker Compose import', 'Template', 'File storage', 'Website', 'Agent', 'Function']) {
    fireEvent.change(search, { target: { value: title } })
    const choice = within(panel).getByText(title).closest('button')!
    expect(choice.disabled).toBe(true)
    expect(choice.textContent).toContain('Coming soon')
    fireEvent.click(choice)
    fireEvent.keyDown(search, { key: 'Enter' })
    expect(within(panel).getByRole('textbox')).toBe(search)
  }
  fireEvent.change(search, { target: { value: 'Database' } })
  fireEvent.keyDown(search, { key: 'Enter' })
  expect(within(panel).getByText('Postgres')).toBeTruthy()
  expect(within(panel).getByText('Redis')).toBeTruthy()
  expect(screen.getAllByRole('dialog')).toEqual([panel])
  click('Back')
  expect(within(panel).getByText('GitHub repository')).toBeTruthy()
  fireEvent.keyDown(within(panel).getByRole('textbox'), { key: 'k', ctrlKey: true })
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(bodies).toHaveLength(0)
})

const directoryService = {
  project_id: project.id, project_slug: project.slug, slug: 'invoices', name: 'Invoice queue',
  kind: 'worker', target_id: 'machine-33',
}

async function searchHosting(value: string) {
  fireEvent.click(await screen.findByRole('button', { name: 'New project' }))
  const panel = await screen.findByRole('dialog', { name: 'New project' })
  const search = within(panel).getByRole('textbox')
  fireEvent.change(search, { target: { value } })
  fireEvent.click(within(panel).getByRole('button', { name: /Search across Hosting/ }))
  return within(panel).getByRole('textbox', { name: 'Search across Hosting' })
}

it('searches across Hosting on demand without sending the input or loading every environment', async () => {
  const directory = vi.fn((query: string) => query.includes('after=')
    ? json({ services: [directoryService] })
    : json({ services: [{ ...directoryService, project_id: 'old', name: 'Invoice from a reused slug' }], next: 'shop-2/first' }))
  const { calls, bodies, client } = setup(<Landing />, { directory })
  await screen.findByRole('link', { name: /Shop/ })
  // The existing home card loads its own overview before the dialog opens.
  const overviews = () => calls.filter(({ path }) => path.includes('/environments/')).map(({ path }) => path)
  await waitFor(() => expect(overviews()).toEqual([path]))
  expect(directory).not.toHaveBeenCalled()
  const input = await searchHosting('invoice queue')
  expect((input as HTMLInputElement).value).toBe('invoice queue')
  await screen.findByText('Invoice queue')
  expect(screen.queryByText('Invoice from a reused slug')).toBeNull()
  fireEvent.change(input, { target: { value: 'shop WORKER invoice' } })
  expect(screen.getByText('Invoice queue')).toBeTruthy()
  expect(directory.mock.calls.map(([q]) => q)).toEqual(['?view=services', '?view=services&after=shop-2%2Ffirst'])
  expect(overviews()).toEqual([path])
  expect(JSON.stringify(client.getQueryCache().getAll().map((query) => query.queryKey))).not.toContain('invoice')
  fireEvent.keyDown(input, { key: 'Enter' })
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith(expect.objectContaining({
    to: '/hosting/apps/$sandboxId', params: { sandboxId: 'machine-33' },
    state: { hostingProject: { id: project.id, slug: project.slug, scope: JSON.stringify([session.base, session.org, session.user]) } },
  })))
  expect(bodies).toHaveLength(0)
})

it('offers instance search even with local hits and opens an unplaced database without a project hint', async () => {
  const { bodies } = setup(<Landing />, { directory: () => json({ services: [] }) })
  const input = await searchHosting('shop')
  await screen.findByText('Project · shop-2')
  fireEvent.change(input, { target: { value: 'no-such-name' } })
  expect(screen.getByText('No matching projects or services.')).toBeTruthy()
  fireEvent.change(input, { target: { value: 'cache' } })
  fireEvent.click(screen.getByRole('button', { name: /Cache Not in a project/ }))
  expect(session.navigate).toHaveBeenCalledWith({ to: '/hosting/databases/$databaseId', params: { databaseId: 'cache' } })
  expect(bodies).toHaveLength(0)
})

it('fails closed on an invalid directory, then retries and preserves the input on Back', async () => {
  const directory = vi.fn().mockResolvedValueOnce(json({ services: [{ ...directoryService, target_id: '../invalid' }] }))
    .mockResolvedValueOnce(json({ services: [directoryService] }))
  setup(<Landing />, { directory })
  await searchHosting('invoice')
  await screen.findByText('Couldn’t search Hosting.')
  expect(screen.queryByText('Invoice queue')).toBeNull()
  click('Try again')
  await screen.findByText('Invoice queue')
  click('Back')
  expect((within(screen.getByRole('dialog')).getByRole('textbox') as HTMLInputElement).value).toBe('invoice')
  expect(screen.queryByText('Invoice queue')).toBeNull()
})

it('cancels an instance search when the caller changes and discards late results', async () => {
  let finish!: (response: Response) => void
  const pending = new Promise<Response>((done) => { finish = done })
  const directory = vi.fn((_query: string, _signal: AbortSignal) => pending)
  const { rerender } = setup(<Landing />, { directory })
  await searchHosting('invoice')
  await waitFor(() => expect(directory).toHaveBeenCalledOnce())
  session.org = 'new'
  act(() => setActiveOrgId(session.org))
  rerender()
  await waitFor(() => expect(directory.mock.calls[0][1].aborted).toBe(true))
  await act(async () => { finish(json({ services: [directoryService] })) })
  expect(screen.queryByText('Invoice queue')).toBeNull()
  expect(screen.queryByRole('dialog')).toBeNull()
})

it('does not display price slots in either project view and keeps local favourites specific to the operator', async () => {
  const storage = new Map<string, string>()
  vi.stubGlobal('localStorage', { getItem: (key: string) => storage.get(key), setItem: (key: string, value: string) => storage.set(key, value) })
  const { rerender, bodies, calls } = setup(<HostingRedesign value={true}><Landing /></HostingRedesign>, {
    capabilities: () => json({ ...caps, show_prices: true }),
  })
  await screen.findByRole('button', { name: 'Favourite Shop' })
  const money = /[€$£]|This month|Monthly usage|Plan allowance|Total/
  expect(document.body.textContent).not.toMatch(money)
  click('Favourite Shop')
  click('List')
  expect(screen.getByRole('table').textContent).not.toMatch(money)
  expect(calls.some(({ path }) => path === '/v1/hosting/prices')).toBe(false)
  expect(button('Favourite Shop').getAttribute('aria-pressed')).toBe('true')
  const search = screen.getByRole('textbox', { name: 'Search projects' })
  fireEvent.change(search, { target: { value: 'absent' } })
  expect(screen.queryByRole('link', { name: 'Shop' })).toBeNull()
  fireEvent.change(search, { target: { value: 'sHoP' } })
  expect(screen.getByRole('link', { name: 'Shop' })).toBeTruthy()
  for (const user of ['second', 'person']) {
    session.user = user
    rerender()
    const favourite = await screen.findByRole('button', { name: 'Favourite Shop' })
    expect(favourite.getAttribute('aria-pressed')).toBe(String(user === 'person'))
  }
  expect(bodies).toEqual([])
})

it('starts an empty project from first run without preselecting suggested apps or rendering any price', async () => {
  const { bodies } = setup(<Landing />, { projects: [], responses: [json(project)] })
  await screen.findByText('Put your first app online')
  expect(document.body.textContent).not.toMatch(/[€$£]|Plan allowance|This month/)
  expect((screen.getByText('Docker image').closest('button'))?.disabled).toBe(true)
  const input = screen.getByLabelText('GitHub repository link')
  fireEvent.change(input, { target: { value: 'https://github.com.evil.test/shop/web' } })
  click('Continue')
  expect(screen.getByRole('alert').textContent).toContain('GitHub repository URL')
  expect(screen.queryByRole('dialog')).toBeNull()
  fireEvent.click(screen.getByText('Empty project'))
  fireEvent.change(screen.getByLabelText('Project name'), { target: { value: 'Shop' } })
  click('Create project')
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith({
    to: '/hosting/$project/production', params: { project: 'shop-2' },
  }))
  expect(bodies).toEqual([{ path: '/v1/hosting/projects', method: 'POST', body: { name: 'Shop' } }])
})

it('reveals archived machines separately and requires an explicit ID to start with one of two copies', async () => {
  const resources = ['a', 'b', 'c'].map((id) => ({
    id: 'copy-' + id, name: id === 'c' ? 'Retired' : 'Desk', status: id === 'c' ? 'archived' : 'running', kind: 'sandbox',
  }))
  const { bodies } = setup(<Landing />, { inventory: { resources, suggestions: [] }, responses: [json(project), placed(2)] })
  await screen.findByText('2 with this name')
  expect(screen.queryByText('Retired')).toBeNull()
  const keep = screen.getByRole('button', { name: /Keep one.*Coming soon/ }) as HTMLButtonElement
  expect(keep.disabled).toBe(true)
  fireEvent.click(keep)
  click('Show 1 archived')
  expect(screen.getByText('Retired')).toBeTruthy()
  click('Hide archived')
  click('Start a project')
  const panel = within(screen.getByRole('dialog'))
  expect(panel.getAllByText('Desk')).toHaveLength(2)
  expect(bodies).toHaveLength(0)
  fireEvent.click(panel.getByText(/copy-b/))
  click('Create project')
  await waitFor(() => expect(session.navigate).toHaveBeenCalledOnce())
  expect(bodies[1]).toEqual({ path: writes, method: 'POST', body: { revision: 1, name: 'Desk', slug: 'desk', sandbox_id: 'copy-b' } })
})

it('retries a palette placement only after explicit review of the current 409 automation fingerprint', async () => {
  const hook = { kind: 'webhook', id: 'incoming', name: 'Deploy previews', event: 'push', sandbox_id: 'jobs' }
  const { bodies } = setup(<ProductionPage slug={project.slug} />, {
    responses: [review('a'.repeat(64), [hook]), review('b'.repeat(64), [{ ...hook, event: 'release' }]), placed(2)],
  })
  fireEvent.click(await screen.findByRole('button', { name: 'Add' }))
  const dialog = screen.getByRole('dialog')
  fireEvent.click(within(dialog).getByText('Add an existing one'))
  fireEvent.click(await within(dialog).findByText('Jobs'))
  click('Add to production')
  await within(dialog).findByText('push')
  fireEvent.submit(dialog.querySelector('form')!)
  expect(bodies).toHaveLength(1)
  click('Confirm and add')
  await within(dialog).findByText('release')
  expect(within(dialog).getByText(/The list changed/)).toBeTruthy()
  expect(within(dialog).queryByText('push')).toBeNull()
  expect(bodies).toHaveLength(2)
  click('Confirm and add')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  const input = { revision: 1, sandbox_id: 'jobs', name: 'Jobs', slug: 'jobs' }
  expect(bodies).toEqual([input, { ...input, automation_fingerprint: 'a'.repeat(64) }, { ...input, automation_fingerprint: 'b'.repeat(64) }]
    .map((body) => ({ method: 'POST', path: writes, body })))
})

it('does not call the previous serving release a successful candidate after a failed replacement', async () => {
  const web = production.components[0]
  const app = web.app!
  const pending = { ...production, components: [{ ...web, app: { ...app, pending_release: '15' } }] }
  let state = 'building'
  const { client } = setup(<ProductionPage slug={project.slug} />, {
    environment: pending, release: () => json(github),
    route: (url) => {
      if (url.endsWith('/releases/15')) return json({ ...github, id: '15', state, detail: state === 'failed' ? 'Build error API_KEY=secret-data' : '' })
      if (url.endsWith('/releases/15/logs')) return json({ next_cursor: '', has_more: false,
        lines: [{ phase: 'build', text: 'Error token=secret-data', timestamp: '2026-12-16T11:02:10Z' }] })
    },
  })
  await screen.findByText(/Building Web/)
  await screen.findByText('Error token=[redacted]')
  state = 'failed'
  act(() => client.setQueryData(['hosting-production', session.base, session.org, session.user, project.slug], {
    ...pending, components: [{ ...web, app: { ...app, last_failure: '15' } }],
  }))
  await screen.findByText('Build failed for Web')
  await screen.findByText('Build error API_KEY=[redacted]')
  expect(screen.getByText('Previous release still serving')).toBeTruthy()
  expect(screen.queryByText(/Web is live/)).toBeNull()
  expect(screen.getByRole('link', { name: 'Show the error' }).getAttribute('href')).toBe('/hosting/apps/box/releases/15')
  expect(JSON.stringify(client.getQueriesData({}))).not.toContain('secret-data')
  expect(document.body.textContent).not.toContain('secret-data')
})

it('only announces success once the same serving release is healthy', async () => {
  const web = production.components[0]
  const pending = { ...web, app: { pending_release: '14', ready: 0, targets: 1 } }
  const { client } = setup(<ProductionPage slug={project.slug} />, {
    environment: { ...production, components: [pending] }, release: () => json(github),
  })
  await screen.findByText(/Building Web/)
  const change = (healthy?: boolean) => act(() => {
    client.setQueryData(['hosting-production', session.base, session.org, session.user, project.slug], {
      ...production, components: [{ ...web, app: { ...web.app, healthy } }],
    })
  })
  change()
  await waitFor(() => expect(screen.queryByText(/Building Web/)).toBeNull())
  expect(screen.queryByText(/Web is live/)).toBeNull()
  change(true)
  await screen.findByText('Web is live at shop.example.test')
  expect(screen.getByRole('link', { name: 'Open' }).getAttribute('href')).toMatch(/^https:\/\/shop.example.test\/?$/)
  expect(button('Toggle logs').getAttribute('aria-expanded')).toBe('false')
})

function sandboxCatalog(url: string) {
  if (url.endsWith('ListSandboxTemplates')) return json({ templates: [{ id: 'ubuntu', name: 'Ubuntu', slug: 'ubuntu' }] })
  if (url.endsWith('ListSandboxMachines')) return json({ machines: [{ id: 'linux-cpu',
    sizes: [{ id: 'small', cpuLimit: 1, memoryMb: '1024', diskMb: '20480' }] }] })
  if (url.endsWith('GetSandboxInstance')) return json({ instance: { id: 'created', status: 'SANDBOX_STATUS_RUNNING' } })
}

async function addSandbox(where: 'home' | 'project' = 'project') {
  if (where === 'home') fireEvent.click(await screen.findByRole('button', { name: 'New project' }))
  else {
    await screen.findByRole('heading', { name: 'Shop' })
    fireEvent.keyDown(document, { key: 'k', metaKey: true })
  }
  fireEvent.click(within(await screen.findByRole('dialog')).getByText('Sandbox'))
  await waitFor(() => expect((button('Create sandbox') as HTMLButtonElement).disabled).toBe(false))
  click('Create sandbox')
}

it('freezes the form after a sandbox timeout and retries the same request before placing it once', async () => {
  const timeout = new AbortController()
  const realTimeout = AbortSignal.timeout.bind(AbortSignal)
  vi.spyOn(AbortSignal, 'timeout').mockImplementation((ms) =>
    ms === 30_000 && !timeout.signal.aborted ? timeout.signal : realTimeout(ms))
  let fail!: (reason: unknown) => void
  const pending = new Promise<Response>((_, reject) => { fail = reject })
  const { calls, bodies } = setup(<ProductionPage slug={project.slug} />, {
    route: sandboxCatalog, responses: [pending, json({ id: 'created' }), json({ component_id: 'sandbox', kind: 'sandbox', revision: 2 })],
  })
  await addSandbox()
  await screen.findByText('Starting the sandbox…')
  const { signal } = calls.find(({ path }) => path.endsWith('/CreateSandbox'))!
  signal.addEventListener('abort', () => fail(signal.reason), { once: true })
  await act(async () => timeout.abort(new DOMException('Timed out', 'TimeoutError')))
  expect(signal.aborted).toBe(true)
  const field = screen.getByRole('textbox', { name: 'Service name' }) as HTMLInputElement
  expect(field.matches(':disabled')).toBe(true)
  expect(screen.getByRole('combobox', { name: 'Machine image' }).matches(':disabled')).toBe(true)
  const alert = await screen.findByRole('alert')
  expect(alert.textContent).toContain('A sandbox may already exist')
  const check = within(alert).getByRole('link', { name: 'Not in a project' })
  expect(check.getAttribute('href')).toBe('/hosting#unplaced')
  expect(check.getAttribute('target')).toBe('_blank')
  fireEvent.change(field, { target: { value: 'edited' } })
  expect(field.value).toBe('dev-box')
  click('Retry same request')
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(bodies.map(({ path }) => path.split('/').pop())).toEqual(['CreateSandbox', 'CreateSandbox', 'placements'])
  expect(bodies[0].body).toMatchObject({ name: 'dev-box', requestId: expect.any(String) })
  expect(bodies[1].body).toEqual(bodies[0].body)
  expect(bodies[2].body).toMatchObject({ name: 'dev-box', sandbox_id: 'created' })
})

it('lets the user edit after a definite sandbox rejection without displaying gateway input', async () => {
  const { bodies } = setup(<ProductionPage slug={project.slug} />, {
    route: sandboxCatalog, responses: [json({ message: 'private-input' }, 400)],
  })
  await addSandbox()
  const alert = await screen.findByRole('alert')
  expect(alert.textContent).toContain('The sandbox request was rejected')
  expect(alert.textContent).not.toContain('private-input')
  const field = screen.getByRole('textbox', { name: 'Service name' }) as HTMLInputElement
  expect(field.matches(':disabled')).toBe(false)
  fireEvent.change(field, { target: { value: 'corrected' } })
  expect(field.value).toBe('corrected')
  expect(button('Create sandbox').matches(':disabled')).toBe(false)
  expect(bodies).toHaveLength(1)
})

it('scrolls to the unplaced inventory from a sandbox recovery link after it loads', async () => {
  session.hash = 'unplaced'
  const scroll = vi.fn()
  const original = HTMLElement.prototype.scrollIntoView
  HTMLElement.prototype.scrollIntoView = scroll
  try {
    let finish!: (response: Response) => void
    const pending = new Promise<Response>((resolve) => { finish = resolve })
    setup(<Landing />, { route: (url) => url === '/v1/hosting/projects' ? pending : undefined })
    const section = await screen.findByRole('region', { name: 'Not in a project' })
    expect(section.id).toBe('unplaced')
    await within(section).findByText('Cache')
    expect(scroll).not.toHaveBeenCalled()
    await act(async () => finish(json({ projects: [project] })))
    await waitFor(() => expect(scroll.mock.contexts).toContain(section))
  } finally {
    HTMLElement.prototype.scrollIntoView = original
  }
})

it.each(['home', 'project'] as const)('keeps a sandbox create mounted through a failed capabilities refresh on %s', async (where) => {
  let finish!: (response: Response) => void
  const pending = new Promise<Response>((resolve) => { finish = resolve })
  let online = true
  const { client, calls, bodies } = setup(where === 'home' ? <Landing /> : <ProductionPage slug={project.slug} />, {
    capabilities: () => online ? json(caps) : json({}, 503), route: sandboxCatalog,
    responses: [...(where === 'home' ? [json(project)] : []), pending, json({ component_id: 'sandbox', kind: 'sandbox', revision: 2 })],
  })
  await addSandbox(where)
  const message = await screen.findByText('Starting the sandbox…')
  const request = calls.find(({ path }) => path.endsWith('/CreateSandbox'))!
  online = false
  await act(async () => { await client.invalidateQueries({ queryKey: ['hosting-capabilities'] }) })
  await waitFor(() => expect(client.getQueryState(['hosting-capabilities', session.base, session.org, session.user])?.status).toBe('error'))
  expect(request.signal.aborted).toBe(false)
  expect(screen.getByText('Starting the sandbox…')).toBe(message)
  await act(async () => finish(json({ id: 'created' })))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(bodies.filter(({ path }) => path.endsWith('/CreateSandbox'))).toHaveLength(1)
  expect(bodies.filter(({ path }) => path === writes)).toHaveLength(1)
})

it('offers scoped repository and branch choices, keeps private variables out of caches and blocks unsupported settings', async () => {
  const { client, bodies } = setup(<Landing />, {
    permissions: ['sandboxes.view', 'sandboxes.read', 'agents.read'],
    route: (url, init) => {
      if (url.includes('/ListGitHub')) {
        expect(new Headers(init.headers).get('x-org-id')).toBe(session.org)
        expect(new Headers(init.headers).get('x-tenant-id')).toBe(session.org)
        const request = JSON.parse(String(init.body))
        expect(request.tenantId).toBe(session.org)
        if (url.endsWith('ListGitHubInstallations')) return json({ installations: [
          { tenantId: 'somebody-else', accountLogin: 'unrelated', installationId: 4, status: 'active' },
          { tenantId: 'org', accountLogin: 'org', installationId: 7, status: 'active' },
        ] })
        expect(request.installationId).toBe(7)
        if (url.endsWith('ListGitHubRepositories')) return json({ total: 1,
          repositories: [{ fullName: 'org/service', defaultBranch: 'main', private: true, language: 'Python' }] })
        if (url.endsWith('ListGitHubBranches')) return json({ branches: [{ name: 'main' }, { name: 'staging' }] })
      }
      if (url.endsWith('ListSandboxTemplates')) return json({ templates: [{ id: 'python', name: 'Python', slug: 'python' }] })
      if (url.endsWith('ListSandboxMachines')) return json({ machines: [{ id: 'linux-cpu',
        sizes: [{ id: 'small', cpuLimit: 1, memoryMb: '1024', diskMb: '20480', price: '€99' }] }] })
      if (url.endsWith('/app-services')) return json({ enabled: true, services: [], limit: 4, storage_gib: 1, can_provision: true, can_link: true })
      if (url.endsWith('/app')) return json({ enabled: true, variables: true, managed_releases: true, private_repo_deploy: true, app_services: true })
    },
  })
  fireEvent.click(await screen.findByRole('button', { name: 'New project' }))
  const panel = within(screen.getByRole('dialog'))
  fireEvent.click(panel.getByText('GitHub repository'))
  fireEvent.click(await panel.findByText('org/service'))
  await waitFor(() => expect(document.querySelector('datalist option[value="staging"]')).toBeTruthy())
  expect(panel.getByRole('combobox', { name: 'Machine image' }).tagName).toBe('BUTTON')
  fireEvent.change(panel.getByLabelText('Start command'), { target: { value: 'python server.py' } })
  fireEvent.change(panel.getByLabelText('Variables'), { target: { value: 'TOKEN=secret-form-value' } })
  await waitFor(() => expect((button('Deploy') as HTMLButtonElement).disabled).toBe(false))
  expect(panel.getByText(/The deployed app will have a public address/)).toBeTruthy()
  expect(screen.getByText('Turn on after the first deploy')).toBeTruthy()
  for (const item of ['Deploy again on every push', 'Detect framework', 'Read .env.example', 'Custom address', 'Preview']) {
    const choice = panel.getByText(item).closest('button')!
    expect(choice.disabled).toBe(true)
    expect(choice.textContent).toContain('Coming soon')
  }
  click('Size')
  expect(document.body.textContent).not.toMatch(/[€$£]|Plan allowance|Monthly usage|Machine usage|Total/)
  expect(JSON.stringify(client.getQueriesData({}))).not.toMatch(/secret-form-value|unrelated|€99/)
  expect(client.getMutationCache().getAll()).toHaveLength(0)
  click('Close')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(bodies).toHaveLength(0)
})

it('allows project creation but blocks Production setup for a member without placement access', async () => {
  const { calls, bodies } = setup(<Landing />, { capabilities: () => json({ ...caps, can_place: false, can_change_production: false }) })
  fireEvent.click(await screen.findByRole('button', { name: 'New project' }))
  const panel = within(screen.getByRole('dialog'))
  for (const name of ['GitHub repository', 'Database', 'Sandbox', 'Start from something that exists']) {
    const row = panel.getByText(name).closest('button')!
    expect(row.disabled).toBe(true)
    expect(row.textContent).toContain('Owner or admin required')
    fireEvent.click(row)
  }
  expect(panel.getByText('Empty project').closest('button')!.disabled).toBe(false)
  expect(calls.some(({ path }) => /ListGitHub|ListSandboxTemplates|app-services/.test(path))).toBe(false)
  expect(bodies).toEqual([])
})




it.each([false, true])('leaves sandbox creation independent of a missing quote (visibility %s)', async (visible) => {
  const { calls, bodies } = setup(<HostingRedesign value={true}><ProductionPage slug={project.slug} /></HostingRedesign>, {
    capabilities: () => json({ ...caps, show_prices: visible }),
    route: (url) => url === '/v1/hosting/prices' ? json({}, 404) : sandboxCatalog(url),
    responses: [json({ id: 'created' }), json({ component_id: 'sandbox', kind: 'sandbox', revision: 2 })],
  })
  await addSandbox()
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(calls.filter(({ path }) => path === '/v1/hosting/prices')).toHaveLength(visible ? 1 : 0)
  expect(bodies.map(({ path }) => path.split('/').pop())).toEqual(['CreateSandbox', 'placements'])
  expect(JSON.stringify(bodies)).not.toMatch(/price|tentative|micros|quote/i)
})
