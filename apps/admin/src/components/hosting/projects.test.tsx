// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ComponentType, ReactNode } from 'react'
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { HostingScope, useHostingInfo, type ProjectHint } from '@/components/layout/shell/hosting-scope'
import { hostingCommands } from '@/components/layout/shell/hosting-targets'
import { setActiveOrgId } from '@/lib/active-org'
import { Route } from '@/routes/hosting/index'
import type { Environment, Project } from '@/server/hosting-projects'
import { PlaceResources } from './place-resources'
import { emptyHosting, usePublishDetail } from './project-navigation'
import { ProductionPage } from './project-overview'

const session = vi.hoisted(() => ({
  org: 'org', user: 'person', base: 'https://gateway.example.test', navigate: vi.fn(), hint: undefined as ProjectHint | undefined,
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.base }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: session.org }], user: { id: session.user } } } }),
}))
vi.mock('@/components/hosting/hosting-overview', () => ({ HostingOverview: () => <h1>Instance overview</h1> }))
vi.mock('@tanstack/react-router', async (load) => ({
  ...await load<typeof import('@tanstack/react-router')>(),
  useLocation: () => session.hint, useNavigate: () => session.navigate,
  Link: ({ children, to, params, state, ...rest }: {
    to: string; children: ReactNode; params?: Record<string, string>; state?: unknown
  }) => <a {...rest} href={to.replace(/\$(\w+)/g, (_, key) => params?.[key] ?? '')} data-state-hint={JSON.stringify(state)}>{children}</a>,
}))

const project: Project = { id: 'shop-id', name: 'Shop', revision: 1, slug: 'shop-2', production_id: 'prod-id' }
const production: Environment = {
  id: 'prod-id', slug: 'production', kind: 'production', project, truncated: false,
  components: [
    { id: 'web', name: 'Web', slug: 'web', sandbox_id: 'box', kind: 'app', placement: 'placed',
      app: { serving_release: '14', url: 'https://shop.example.test', targets: 1, ready: 1, healthy: true } },
    { id: 'old', name: 'Old', slug: 'old', sandbox_id: 'reused', kind: 'worker', placement: 'machine_replaced' },
    { id: 'gone', name: 'Gone', slug: 'gone', kind: 'sandbox', placement: 'missing' },
    { id: 'db', name: 'Orders', slug: 'orders', service_id: 'orders', kind: 'postgres', placement: 'placed', database_status: 'ready' },
  ],
  links: [{ component_id: 'web', service_id: 'outside', state: 'saved', outside_environment: true }],
}
const inventory = {
  resources: [
    { id: 'box', kind: 'app', name: 'Web', status: 'running' },
    { id: 'jobs', kind: 'worker', name: 'Jobs', status: 'running' },
    { id: 'skip', kind: 'app', name: 'Extra', status: 'running' },
    { id: 'cache', kind: 'redis', name: 'Cache', status: 'ready' },
  ],
  suggestions: [{ repository: 'org/site', sandbox_ids: ['box', 'jobs', 'skip'] }],
}
const caps = { enabled: true, can_write: true, can_place: true, can_change_production: true, can_delete: true }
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
} = {}) {
  const calls: { path: string; signal: AbortSignal }[] = []
  const bodies: { path: string; method: string; body: unknown }[] = []
  const respond = vi.fn(async (url: string, init: RequestInit) => {
    const p = new URL(url, session.base).pathname
    calls.push({ path: p, signal: init.signal! })
    if (p === '/v1/hosting/capabilities') return options.capabilities?.() ?? json(caps)
    if (p === '/v1/hosting/unplaced') return json(inventory)
    if (p.endsWith('ListSandboxInstances')) return json({ instances: [
      { id: 'box', labels: { framework: 'python', note: 'private' }, image: 'ubuntu:24.04' },
    ] })
    if (init.method !== 'GET') {
      bodies.push({ path: p, method: init.method!, body: JSON.parse(String(init.body)) })
      const response = options.responses?.shift()
      if (!response) throw new Error('Unexpected write')
      return response
    }
    if (p === '/v1/hosting/projects') return json({ projects: [project] })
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
  vi.spyOn(Route, 'useSearch').mockReturnValue({})
  vi.spyOn(Route, 'useNavigate').mockReturnValue(session.navigate)
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  vi.unstubAllGlobals()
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
  const { client, calls } = setup(<Landing />, { capabilities: () => json({ enabled: true }) })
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

it('renders a single environment, shows partial and external links and never opens a replacement', async () => {
  const { calls } = setup(<ProductionPage slug={project.slug} />, {
    capabilities: () => json({ enabled: true }), environment: { ...production, truncated: true },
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

it('allows a writer to rename and create, without offering placement or deletion', async () => {
  setup(<ProductionPage slug={project.slug} />, { capabilities: () => json({ enabled: true, can_write: true }) })
  await screen.findByText('/hosting/shop-2/production')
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
  usePublishDetail({ ...emptyHosting, name: 'Instance', deployments: [{ id: 'other', name: 'Unrelated' }] }, { kind: 'app', id })
  return null
}

it.each(['direct', 'matches', 'wrong-resource', 'other-user'])('resolves the project from a verified hint only (%s)', async (mode) => {
  const scope = JSON.stringify([session.base, session.org, mode === 'other-user' ? 'other' : session.user])
  if (mode !== 'direct') session.hint = { scope, slug: project.slug, id: project.id }
  const { calls } = setup(<Detail id={mode === 'wrong-resource' ? 'other' : 'box'} />)
  const context = screen.getByLabelText('Context')
  await waitFor(() => expect(context.textContent).toContain(mode === 'matches' ? 'Shop' : 'Instance'))
  expect(context.textContent?.includes('Unrelated')).toBe(mode !== 'matches')
  expect(calls.filter((entry) => entry.path.includes('/environments/'))).toHaveLength(['matches', 'wrong-resource'].includes(mode) ? 1 : 0)
})
