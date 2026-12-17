// @vitest-environment jsdom
import { webcrypto } from 'node:crypto'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { HostingScope } from '@/components/layout/shell/hosting-scope'
import { setActiveOrgId } from '@/lib/active-org'
import { HostingRedesign } from '@/lib/hosting-redesign'
import { ProjectList } from './project-list'
import { ProductionPage } from './project-overview'
import { acknowledgment } from './start-site'
import { useProjectCapabilities } from './use-projects'

const session = vi.hoisted(() => ({
  org: 'org', user: 'person', base: 'https://gateway.example.test', navigate: vi.fn(),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.base }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: session.org }], user: { id: session.user } } } }),
}))
vi.mock('@tanstack/react-router', async (load) => ({
  ...await load<typeof import('@tanstack/react-router')>(),
  useRouterState: ({ select }: { select: (state: unknown) => unknown }) =>
    select({ location: { state: {}, hash: '' }, resolvedLocation: { state: {} } }),
  useNavigate: () => session.navigate,
  Link: ({ children, to, params, search, state: _state, ...rest }: {
    to: string; children: ReactNode; params?: Record<string, string>; search?: unknown; state?: unknown
  }) => <a {...rest} href={to.replace(/\$(\w+)/g, (_, key) => params?.[key] ?? '')}
    data-search={JSON.stringify(search)}>{children}</a>,
}))

const uuid = (i: number) => '12345678-1234-4234-8234-' + String(i).padStart(12, '0')
const shop = { name: 'Shop', slug: 'shop', id: uuid(1), production_id: uuid(2), revision: 5 }
const docs = { name: 'Docs', slug: 'docs', id: uuid(11), production_id: uuid(12), revision: 3 }
const product = { slug: 'marketing', status: 'active', current_version: 4, file_count: 12, total_bytes: 40960,
  last_published_at: '2026-12-16T12:34:56Z', url: 'https://marketing.sites.example.test' }
const loose = { kind: 'site', id: uuid(20), name: 'marketing', status: 'active', product }
const placed = { kind: 'site', id: uuid(30), slug: 'marketing', name: 'Marketing', placement: 'placed',
  placement_id: uuid(31), product_id: loose.id, product }
const missing = { kind: 'site', id: uuid(40), slug: 'old-site', name: 'Old site', placement: 'missing', placement_id: uuid(41) }
const environment = (project: typeof shop, components: unknown[]) => ({ id: project.production_id, slug: 'production',
  kind: 'production', project, components, links: [], bucket_links: [], truncated: false })
const full = { hosting_redesign: true, enabled: true, can_write: true, can_place: true, can_change_production: true,
  can_delete: true, product_placements: true, sites: true, can_place_sites: true }
const projects = '/v1/hosting/projects'
const placements = projects + '/' + shop.id + '/environments/' + shop.production_id + '/placements'
const json = (data: unknown, status = 200) => Response.json(data, { status })

function Home() {
  const { data } = useProjectCapabilities()
  return data ? <ProjectList caps={data} page={0} onPage={() => {}} /> : null
}

type Page = 'home' | 'map' | 'overview' | 'settings'
function setup(page: Page, options: {
  caps?: Record<string, boolean>; components?: unknown[]; selected?: string
  route?: (path: string, init: RequestInit) => Response | Promise<Response> | undefined
} = {}) {
  let caps: Record<string, boolean> = { ...full, ...options.caps }
  const components = options.components ?? []
  const calls: Array<{ path: string; init: RequestInit }> = []
  vi.stubGlobal('fetch', async (url: string, init: RequestInit = {}) => {
    const { pathname, search } = new URL(url, session.base)
    const path = pathname + search
    calls.push({ path, init })
    const response = options.route?.(path, init)
    if (response) return response
    if (path === '/api/access/me') return json({ enforced: true, permissions: ['sandboxes.view', 'sandboxes.read'] })
    if (path.endsWith('ListSandboxInstances')) return json({ instances: [] })
    if (init.method && init.method !== 'GET') throw new Error('Unexpected write ' + init.method + ' ' + path)
    if (path === '/v1/hosting/capabilities') return json(caps)
    if (path === projects) return json({ projects: [shop, docs] })
    if (path === '/v1/hosting/unplaced') return json({ resources: [], suggestions: [] })
    if (path === '/v1/hosting/unplaced?include=products') return json({ resources: [loose], suggestions: [] })
    if (path === projects + '/shop/environments/production?include=products') return json(environment(shop, components))
    if (path === projects + '/shop/environments/production') return json({ ...environment(shop, []), bucket_links: undefined })
    if (path === projects + '/docs/environments/production?include=products') return json(environment(docs, []))
    if (path === projects + '/docs/environments/production') return json({ ...environment(docs, []), bucket_links: undefined })
    if (path.startsWith(projects + '?view=services')) return json({ services: [] })
    return json({}, 404)
  })
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = (current: Page = page) =>
    <QueryClientProvider client={client}><HostingRedesign value><HostingScope>
      {current === 'home' ? <Home /> : <ProductionPage slug={shop.slug} search={current === 'map' ? {} :
        { service: options.selected ?? placed.id, tab: current }} />}
    </HostingScope></HostingRedesign></QueryClientProvider>
  const view = render(tree())
  return {
    calls, client, rerender: (next: Page) => view.rerender(tree(next)),
    writes: () => calls.filter((call) => call.path.startsWith('/v1/hosting') && call.init.method && call.init.method !== 'GET')
      .map((call) => ({ path: call.path, method: call.init.method, body: JSON.parse(String(call.init.body)) })),
    access: async (next: Record<string, boolean>) => {
      caps = { ...caps, ...next }
      await act(async () => { await client.invalidateQueries({ queryKey: ['hosting-capabilities'] }) })
    },
  }
}

const button = (name: string | RegExp) => screen.getByRole<HTMLButtonElement>('button', { name })
const click = (name: string | RegExp) => fireEvent.click(button(name))
const ack = () => screen.getByRole<HTMLInputElement>('checkbox', { name: acknowledgment })
async function choose(label: string, option: string) {
  const trigger = await screen.findByRole('combobox', { name: label })
  await waitFor(() => expect(trigger.matches(':disabled')).toBe(false))
  fireEvent.keyDown(trigger, { key: 'Enter' })
  fireEvent.click(await screen.findByRole('option', { name: option }))
}
async function openSiteForm() {
  // An empty project opens the palette by itself.
  await waitFor(() => expect(screen.queryByRole('dialog') ?? screen.queryByRole('button', { name: 'Add' })).toBeTruthy())
  if (!screen.queryByRole('dialog')) click('Add')
  fireEvent.click(await screen.findByRole('button', { name: /^Website Choose an existing website/ }))
  fireEvent.click(await screen.findByRole('button', { name: /^marketing Published · v4/ }))
  await screen.findByRole('checkbox', { name: acknowledgment })
}

beforeEach(() => {
  session.org = 'org'
  session.user = 'person'
  setActiveOrgId(session.org)
  vi.stubGlobal('crypto', webcrypto)
  vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener() {}, removeEventListener() {} }))
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  // Radix Select needs these pointer and scrolling hooks in jsdom.
  Element.prototype.hasPointerCapture ??= () => false
  Element.prototype.releasePointerCapture ??= () => {}
  Element.prototype.scrollIntoView ??= () => {}
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  session.navigate.mockReset()
  setActiveOrgId(null)
})

it('shows one neutral title for an unknown service whatever the reader can see', async () => {
  const unknown = '12345678-1234-4234-8234-999999999999'
  setup('overview', { selected: unknown })
  await screen.findByText('Service not found in Production')
  cleanup()
  setup('overview', { selected: unknown, caps: { buckets: true } })
  await screen.findByText('Service not found in Production')
  expect(screen.queryByText(/Website not found|File storage not found/)).toBeNull()
})

it('keeps the original reads and the old Website entry without product placements', async () => {
  const { calls } = setup('home', { caps: { product_placements: false } })
  await screen.findByRole('link', { name: 'Shop' })
  fireEvent.click(await screen.findByRole('button', { name: 'New project' }))
  expect(button(/^Website A static site from a repository/)).toBeTruthy()
  await waitFor(() => expect(calls.some((call) => call.path === '/v1/hosting/unplaced')).toBe(true))
  expect(calls.filter((call) => call.path.includes('include='))).toEqual([])
  expect(screen.queryByText(/Websites, /)).toBeNull()
})

it('shows websites to a reader but offers no picker, move or detach without can_place_sites', async () => {
  const view = setup('home', { caps: { can_place_sites: false }, components: [placed] })
  await screen.findByText('Websites, 1')
  expect(screen.queryByRole('button', { name: 'Start a project' })).toBeNull()
  expect(screen.queryByRole('button', { name: 'Move to project' })).toBeNull()
  fireEvent.click(await screen.findByRole('button', { name: 'New project' }))
  const entry = button(/^Website Choose an existing website/)
  expect(entry.disabled).toBe(true)
  expect(entry.textContent).toContain('Sites write access required')
  view.rerender('settings')
  await screen.findByText('Move to another project')
  expect(screen.getByText('You need Sites write access to move or remove this website.')).toBeTruthy()
  expect(button('Move').disabled).toBe(true)
  expect(button('Remove').disabled).toBe(true)
  expect(screen.getByRole('combobox', { name: 'Destination project' }).matches(':disabled')).toBe(true)
  expect(view.calls.some((call) => call.path === projects + '/shop/environments/production?include=products')).toBe(true)
  expect(view.writes()).toEqual([])
})

it('reads every page of the inventory in one include mode and follows the cursor as given', async () => {
  const cursor = 'opaque/+=?x'
  const { calls } = setup('home', { route(path) {
    if (path === '/v1/hosting/unplaced?include=products') return json({ resources: [loose], suggestions: [], next: cursor })
    if (path === '/v1/hosting/unplaced?include=products&after=' + encodeURIComponent(cursor)) {
      return json({ resources: [{ ...loose, id: uuid(21), name: 'docs-site', product: { ...product, slug: 'docs-site' } }], suggestions: [] })
    }
  } })
  await screen.findByText('Websites, 2')
  expect(calls.filter((call) => call.path.startsWith('/v1/hosting/unplaced')).map((call) => call.path)).toEqual([
    '/v1/hosting/unplaced?include=products', '/v1/hosting/unplaced?include=products&after=' + encodeURIComponent(cursor),
  ])
})

it('places a website once, checks an ambiguous result and replays the identical request only on request', async () => {
  let attempt = 0
  const result = { component_id: uuid(60), placement_id: uuid(61), kind: 'site', revision: 6 }
  const view = setup('map', { route(path, init) {
    if (path === placements && init.method === 'POST') return ++attempt === 1 ? Promise.reject(new TypeError('timeout')) : json(result)
  } })
  await openSiteForm()
  expect(button('Add to project').disabled).toBe(true)
  fireEvent.click(ack())
  click('Add to project')
  await screen.findByRole('button', { name: 'Check project' })
  expect(view.writes()).toHaveLength(1)
  expect(screen.getByLabelText('Name in this project').matches(':disabled')).toBe(true)
  click('Check project')
  await screen.findByRole('button', { name: 'Retry same request' })
  expect(view.writes()).toHaveLength(1)
  click('Retry same request')
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith(expect.objectContaining({
    params: { project: 'shop' }, state: { hostingReturn: expect.objectContaining({ resource: 'site/' + result.component_id }) },
  })))
  const writes = view.writes()
  expect(writes).toEqual([{ path: placements, method: 'POST', body: { request_id: expect.stringMatching(/^[0-9a-f-]{36}$/),
    revision: shop.revision, site_id: loose.id, slug: 'marketing', name: 'marketing', automation_acknowledged: true } }, writes[0]])
})

it('asks for a fresh review after a conflict instead of retrying', async () => {
  const view = setup('map', { route(path, init) {
    if (path === placements && init.method === 'POST') return json({ error: 'project changed, reload before editing' }, 409)
  } })
  await openSiteForm()
  fireEvent.click(ack())
  click('Add to project')
  await screen.findByRole('button', { name: 'Reload project' })
  click('Reload project')
  await waitFor(() => expect(ack().checked).toBe(false))
  expect(button('Add to project').disabled).toBe(true)
  expect(view.writes()).toHaveLength(1)
})

it.each([
  ['loses Sites write access', { can_place_sites: false }],
  ['changes role', { can_delete: false }],
])('closes the website form and drops the choice when the caller %s', async (_, change) => {
  const view = setup('map')
  await openSiteForm()
  fireEvent.click(ack())
  await view.access(change)
  await waitFor(() => expect(screen.queryByRole('checkbox', { name: acknowledgment })).toBeNull())
  await view.access(full)
  await openSiteForm()
  expect(ack().checked).toBe(false)
  expect(view.writes()).toEqual([])
})

it('drops a website form opened from Projects when the role changes', async () => {
  const view = setup('home')
  fireEvent.click(await screen.findByRole('button', { name: 'Start a project' }))
  await screen.findByRole('checkbox', { name: acknowledgment })
  expect(screen.getByLabelText('Project name')).toBeTruthy()
  fireEvent.click(ack())
  await view.access({ can_delete: false })
  await waitFor(() => expect(screen.queryByRole('checkbox', { name: acknowledgment })).toBeNull())
  expect(view.writes()).toEqual([])
})

it('moves a placed website with one request and opens it in the destination', async () => {
  const moved = { component_id: uuid(62), placement_id: uuid(63), kind: 'site', revision: 4, source_revision: 6 }
  const view = setup('settings', { components: [placed], route(path, init) {
    if (path === placements + '/' + placed.id + '/move' && init.method === 'POST') return json(moved)
  } })
  await choose('Destination project', 'Docs')
  click('Move')
  const dialog = within(await screen.findByRole('dialog'))
  await dialog.findByLabelText('Name in Docs')
  fireEvent.click(dialog.getByRole('button', { name: 'Move website' }))
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith(expect.objectContaining({
    to: '/hosting/$project/production', params: { project: 'docs' }, search: { service: moved.component_id, tab: 'overview' }, replace: true,
  })))
  expect(view.writes()).toEqual([{ path: placements + '/' + placed.id + '/move', method: 'POST', body: {
    request_id: expect.stringMatching(/^[0-9a-f-]{36}$/), revision: shop.revision, placement_id: placed.placement_id,
    destination_project_id: docs.id, destination_environment_id: docs.production_id, destination_revision: docs.revision,
    slug: 'marketing', name: 'Marketing',
  } }])
})

it('drops a chosen destination when the role changes', async () => {
  const view = setup('settings', { components: [placed] })
  await choose('Destination project', 'Docs')
  expect(button('Move').disabled).toBe(false)
  await view.access({ can_delete: false })
  await waitFor(() => expect(button('Move').disabled).toBe(true))
  await waitFor(() => expect(screen.getByRole('combobox', { name: 'Destination project' }).textContent).toBe('Choose a project'))
  expect(button('Move').disabled).toBe(true)
})

it('offers only removal for a missing card and removes the grouping alone', async () => {
  const view = setup('settings', { components: [missing], selected: missing.id, route(path, init) {
    if (path === placements + '/' + missing.id && init.method === 'DELETE') return json({ ...shop, revision: 6 })
  } })
  await screen.findByText('Remove from project')
  expect(screen.queryByText('Move to another project')).toBeNull()
  expect(screen.queryByRole('link', { name: /Open in Sites/ })).toBeNull()
  click('Remove')
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Remove from project' }))
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith(expect.objectContaining({ params: { project: 'shop' }, replace: true })))
  expect(view.writes()).toEqual([{ path: placements + '/' + missing.id, method: 'DELETE',
    body: { revision: shop.revision, placement_id: missing.placement_id } }])
})

it('keeps websites out of the generic resource removal and blocks deleting their project', async () => {
  setup('map', { components: [placed, missing] })
  await screen.findByText(/Old site · Website missing/)
  fireEvent.keyDown(await screen.findByRole('button', { name: 'Project settings' }), { key: 'Enter' })
  const menu = within(await screen.findByRole('menu'))
  expect(menu.queryByText('Remove resource')).toBeNull()
  fireEvent.click(menu.getByText('Delete project'))
  expect(await screen.findByText('Remove each website in its Settings before deleting this project.')).toBeTruthy()
})

it('links a published website only to its supplied address and the Sites pages', async () => {
  setup('overview', { components: [placed] })
  await screen.findByText('Last published')
  expect(screen.getByRole('link', { name: /marketing\.sites\.example\.test/ }).getAttribute('href'))
    .toBe('https://marketing.sites.example.test/')
  expect(screen.getByRole('link', { name: /Open in Sites/ }).getAttribute('href')).toBe('/sites/marketing')
  expect(screen.getByRole('link', { name: 'Versions' }).getAttribute('data-search')).toBe(JSON.stringify({ tab: 'versions' }))
})
