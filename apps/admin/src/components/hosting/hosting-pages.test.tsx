// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { HostingScope, useHostingInfo } from '@/components/layout/shell/hosting-scope'
import { HostingRedesign } from '@/lib/hosting-redesign'
import { setActiveOrgId } from '@/lib/active-org'
import type { AppStatus, Release } from '@/server/sandbox-app'
import type { AppDatabase } from '@/server/app-services'
import { HostingApp } from './hosting-app'
import { HostingDatabase } from './hosting-database'
import { ProductionPage } from './project-overview'

const session = vi.hoisted(() => ({
  org: 'org', user: undefined as string | undefined, role: 1, base: 'https://gw.example.test', hash: '', project: false, navigate: vi.fn(),
}))

vi.mock('@tanstack/react-router', async (actual) => ({
  ...await actual<typeof import('@tanstack/react-router')>(),
  useLocation: () => session.hash,
  useRouterState: ({ select }: { select: (state: unknown) => unknown }) => select({ location: { state: {
    hostingProject: session.project ? { id: 'p', slug: 'shop', scope: JSON.stringify([session.base, session.org, session.user]) } : undefined,
  } } }),
  useNavigate: () => session.navigate,
  Link: ({ to, children, params, search, ...rest }: {
    to: string; children: ReactNode; params?: Record<string, string>; search?: Record<string, string>; 'aria-current'?: 'page'
  }) => (
    <a aria-current={rest['aria-current']} href={to.replace(/\$(\w+)/g, (_, key) => params?.[key] ?? '') +
      (search?.tab ? '?tab=' + search.tab : '')}>{children}</a>
  ),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.base }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { user: { id: session.user }, organizations: [{ id: session.org, role: session.role }] } } }),
}))
vi.mock('@/hooks/auth', async () => ({
  ...await import('@/hooks/auth/use-auth'),
  useCurrentWorkspace: (read: boolean) => read ? { data: { id: 'workspace' } } : {},
  useWorkspaceMembers: (id?: string) => id ? { data: [{ userId: 'user-7', name: 'Taylor' }] } : {},
}))
vi.mock('@/hooks/sites/use-sites', () => ({
  useSites: () => ({}), useHostingCapabilities: () => ({}),
}))
vi.mock('./use-hosting-inventory', () => ({
  useHostingInventory: () => ({ instanceName: 'shop', agents: [], buckets: [], queries: [], problems: [] }),
}))

function Active() {
  const info = useHostingInfo()
  return <output aria-label="Selected">{info?.active} / {info?.crumb}</output>
}

function show(page: ReactNode) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const wrap = () => (
    <QueryClientProvider client={client}>
      <HostingRedesign value={true}><HostingScope><Active />{page}</HostingScope></HostingRedesign>
    </QueryClientProvider>
  )
  const rendered = render(wrap())
  return {
    client,
    reload: () => act(async () => { await client.refetchQueries({ type: 'active' }) }),
    rerender: () => rendered.rerender(wrap()),
  }
}

const release: Release = {
  id: 'r1', state: 'live', kind: 'github', created_at: '2026-08-02T12:45:06Z',
  repo: 'acme/shop', ref: 'main', commit_author: 'Mira', commit_sha: 'a'.repeat(40), commit_message: 'Add delivery dates',
  detail: '', port: 3000, duration_ms: 88000, live_at: '2026-08-02T12:46:34Z',
}
const app: AppStatus = {
  published: true, keep_running: true, revision: 1, status: 'live', healthy: true,
  active_release: release.id, history: [release], port: 3000, url: 'https://shop.example.test',
  domain: 'example.test', domain_verified: true,
}
const orders: AppDatabase = { id: 'db1', kind: 'postgres', name: 'orders', status: 'ready', linked_apps: [] }

function setup() {
  const options = {
    permissions: ['sandboxes.view', 'sandboxes.read', 'sandboxes.write', 'sandboxes.delete'],
    production: true, enabled: true, status: 'SANDBOX_STATUS_RUNNING', name: 'Storefront', app, release,
    pushes: true, showPrices: false, saved: false, machineConfig: undefined as Record<string, unknown> | undefined,
    push: (_init: RequestInit): Response | Promise<Response> => new Response(null, { status: 404 }),
    databases: [orders], fault: '', code: 503, inspect: false, appLines: true, blocked: '', stalePlacement: false, sandbox: false,
  }
  const requests: string[] = []
  const respond = vi.fn(async (url: string, init: RequestInit) => {
    const { pathname: path, search } = new URL(url, session.base)
    requests.push(path + search)
    if (options.blocked && path.endsWith(options.blocked)) return new Promise<Response>(() => {})
    if (options.fault && path.endsWith(options.fault)) return Response.json({ error: 'private failure' }, { status: options.code })
    if (path === '/v1/hosting/apps/web/push-deploy') return options.push(init)
    if (path === '/api/access/me') return Response.json({ enforced: true, permissions: options.permissions })
    if (path === '/v1/hosting/capabilities') return Response.json({
      show_prices: options.showPrices,
      hosting_redesign: true, enabled: true, can_write: true, can_delete: options.production,
      can_place: options.production, can_change_production: options.production,
    })
    if (path === '/v1/hosting/projects/shop/environments/production') return Response.json({
      id: 'prod', kind: 'production', slug: 'production', truncated: false,
      project: { id: 'p', slug: 'shop', name: 'Shop', production_id: 'prod', revision: 2 },
      components: [
        { id: 'api', slug: 'api', kind: options.sandbox ? 'sandbox' : options.app.worker ? 'worker' : 'app', placement: 'placed', name: 'Shop API', sandbox_id: 'web' },
        { id: 'store', slug: 'store', kind: options.databases[0]?.kind, placement: 'placed', name: 'Orders',
          service_id: 'db1', database_status: 'ready' },
      ],
      links: [{ component_id: 'api', service_id: 'db1', state: 'both' }],
    })
    if (path.endsWith('/unplaced')) return Response.json({ resources: options.stalePlacement ? [{ id: 'web', kind: 'app' }] : [] })
    if (path.endsWith('/ListGitHubInstallations')) return Response.json({ installations: [
      { accountLogin: 'acme', installationId: '1', tenantId: 'foreign', status: 'active' },
      { accountLogin: 'acme', installationId: '9007199254740993', tenantId: 'org', status: 'active' },
      { accountLogin: 'tools', installationId: '9007199254740997', tenantId: 'org', status: 'active' },
    ] })
    if (path.endsWith('/ListGitHubBranches')) return Response.json({ branches: [{ name: 'main' }, { name: 'Team/Prod' }] })
    if (path.endsWith('/ListGitHubRepositories') && JSON.parse(String(init.body)).installationId === '9007199254740997') {
      return Response.json({ repositories: [
        { id: '17', fullName: 'tools/secret', private: true, defaultBranch: 'main' },
        { id: '9223372036854775807', fullName: 'tools/demo', defaultBranch: 'stable' },
        { id: 9007199254740992, fullName: 'tools/rounded', defaultBranch: 'main' },
      ] })
    }
    if (path.endsWith('/ListGitHubRepositories')) return Response.json({ repositories: [
      { id: '1', fullName: 'acme/shop-copy', defaultBranch: 'main' },
      { id: '9007199254740995', fullName: 'acme/shop', defaultBranch: 'production' },
    ] })
    if (path.endsWith('/ListSandboxInstances')) return Response.json({ instances: [], total: 0 })
    if (path.endsWith('/TerminateSandbox')) return Response.json({ success: true })
    if (path.endsWith('/GetSandboxInstance')) return Response.json({
      instance: { id: 'web', name: options.name, status: options.status, backend: 'isolated', sessionId: 'active',
        config: options.machineConfig, ...(options.saved && { resizeRevision: 'revision', continuity: { saveState: 'verified' } }) },
    })
    if (path.endsWith('/ListSandboxMachines')) return Response.json({ machines: [{ id: 'linux-cpu', sizes: [
      { id: 'small', cpuLimit: 1, memoryMb: '1024', diskMb: '20480' },
      { id: 'nano', cpuLimit: 0.5, memoryMb: '512', diskMb: '20480' },
    ] }] })
    if (path.endsWith('/app-services')) return Response.json(search
      ? { enabled: options.enabled }
      : { services: options.databases, limit: 4, storage_gib: 1, can_provision: true, can_link: true, can_connect: true, can_delete: true })
    if (path.endsWith('/inspect')) {
      const { action } = JSON.parse(String(init.body))
      if (action === 'tables') return Response.json({ columns: ['Schema', 'Table'], rows: options.inspect ? [['public', 'orders']] : [] })
      return Response.json({ columns: ['Item'], rows: [['customer-row']] })
    }
    if (path.endsWith('/variables')) return Response.json({ version: 'v1', variables: [] })
    if (path.endsWith('/probe')) return Response.json({ ok: true })
    if (path.endsWith('/app')) return Response.json(search.includes('capabilities')
      ? { enabled: options.enabled, managed_releases: true, variables: true, app_services: true, workers: true, push_deploys: options.pushes } : options.app)
    if (path.endsWith('/logs/history')) return Response.json({
      enabled: options.appLines, retention_days: 7, rows: options.appLines ? [
        { sandbox_id: 'web', source: 'app', command: 'release r1', stream: 'stdout', line: 'Serving', ts: release.live_at },
        { sandbox_id: 'web', source: 'shell', command: 'release r1', stream: 'stdout', line: 'shell-other' },
        { sandbox_id: 'wrong', source: 'app', command: 'release r1', stream: 'stdout', line: 'tenant-other' },
        { sandbox_id: 'web', source: 'app', command: 'release r2', stream: 'stderr', line: 'older release' },
      ] : [],
    })
    if (path.endsWith('/logs')) return Response.json({ lines: [], has_more: false, next_cursor: '' })
    if (path.includes('/releases/')) return Response.json(options.release)
    throw new Error('Unexpected request')
  })
  vi.stubGlobal('fetch', respond)
  return { options, requests, respond }
}

beforeEach(() => {
  session.org = 'org'
  session.user = undefined
  session.role = 1
  session.hash = ''
  session.project = false
  session.navigate.mockReset()
  session.base = 'https://gw.example.test'
  setActiveOrgId(session.org)
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  setActiveOrgId(null)
  vi.unstubAllGlobals()
})

it.each([
  { page: <HostingApp sandboxId="web" />, label: 'Loading app' },
  { page: <HostingApp sandboxId="web" releaseId="r1" />, label: 'Loading release' },
  { page: <HostingDatabase databaseId="db1" />, label: 'Loading database' },
])('shows the page skeleton while checking access ($label)', ({ page, label }) => {
  const { options } = setup()
  options.blocked = '/access/me'
  show(page)
  expect(screen.getByText(label).closest('[aria-busy=true]')).toBeTruthy()
  expect(screen.queryByRole('heading')).toBeNull()
})

it.each([
  { page: <HostingApp sandboxId="web" />, endpoint: '/GetSandboxInstance', title: 'Couldn’t load the app', after: 'Storefront' },
  { page: <HostingApp sandboxId="web" releaseId="r1" />, endpoint: '/releases/r1', title: 'Couldn’t load the release', after: 'Add delivery dates' },
  { page: <HostingDatabase databaseId="db1" />, endpoint: '/app-services', title: 'Couldn’t load databases', after: 'orders' },
])('retries the failed page without reflecting the gateway body ($title)', async ({ page, endpoint, title, after }) => {
  const { options } = setup()
  options.fault = endpoint
  show(page)
  await screen.findByText(title)
  expect(document.body.innerHTML).not.toContain('private failure')
  options.fault = ''
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  await screen.findByRole('heading', { name: after })
})

it.each([
  { page: <HostingApp sandboxId="web" />, title: 'App hosting is off for this instance' },
  { page: <HostingApp sandboxId="web" releaseId="r1" />, title: 'App hosting is off for this instance' },
  { page: <HostingDatabase databaseId="db1" />, title: 'Databases are off for this instance' },
])('omits actions and sensitive reads with the feature off ($title)', async ({ page, title }) => {
  const { options, requests } = setup()
  options.enabled = false
  show(page)
  await screen.findByText(title)
  expect(requests.some((path) => /inspect|releases|limit=25|variables/.test(path))).toBe(false)
  expect(screen.queryByRole('button')).toBeNull()
})

it.each([
  { page: <HostingApp sandboxId="web" />, title: 'You don’t have access to this app' },
  { page: <HostingDatabase databaseId="db1" />, title: 'You don’t have access to this database' },
])('does not read sandbox resources when access is denied ($title)', async ({ page, title }) => {
  const { options, requests } = setup()
  options.permissions = ['sites.view']
  show(page)
  await screen.findByText(title)
  expect(requests).toEqual(['/api/access/me'])
})

it('routes a plain sandbox back to its machine and shows a real empty history for an app', async () => {
  const { options } = setup()
  options.app = { published: false, revision: 0, keep_running: false }
  const { reload } = show(<HostingApp sandboxId="web" />)
  await screen.findByText('No app on this sandbox')
  expect(screen.getByText('Open sandbox').getAttribute('href')).toBe('/deployments/sandboxes/web')
  options.app = { ...app, history: [], active_release: undefined }
  await reload()
  await screen.findByText('No releases yet.')
})

it('drops stale application content when the machine is deleted while open', async () => {
  const { options } = setup()
  const { reload } = show(<HostingApp sandboxId="web" />)
  await screen.findAllByText('Add delivery dates')
  options.status = 'SANDBOX_STATUS_DELETED'
  await reload()
  await screen.findByText('App not found')
  expect(screen.queryByText('Add delivery dates')).toBeNull()
  expect(screen.queryByText('Storefront')).toBeNull()
})

it('gives a missing release priority over an older history row and exits to its app', async () => {
  const { options } = setup()
  const { reload } = show(<HostingApp sandboxId="web" releaseId="r1" />)
  await screen.findAllByText('Add delivery dates')
  options.fault = '/releases/r1'
  options.code = 404
  await reload()
  await screen.findByText('Release not found')
  expect(screen.getByText('Back to app').getAttribute('href')).toBe('/hosting/apps/web')
  expect(screen.queryByText('Add delivery dates')).toBeNull()
})

it('clears database samples when the catalog loses the selected database', async () => {
  const { options } = setup()
  options.inspect = true
  const { client, reload } = show(<HostingDatabase databaseId="db1" />)
  const sample = await screen.findByText('customer-row')
  expect(sample.closest('[data-ph-block]')).toBeTruthy()
  expect(screen.getByLabelText('Selected').textContent).toBe('stores / orders')
  expect(JSON.stringify(client.getQueryCache().getAll().map((q) => q.state))).not.toContain('customer-row')
  options.databases = []
  await reload()
  await screen.findByText('Database not found')
  expect(screen.queryByText('customer-row')).toBeNull()
})

it.each([
  { state: 'failed', label: 'Failed' }, { state: 'building', label: 'Building' }, { state: 'unhealthy', label: 'Unhealthy' },
] as const)('shows $state release steps and suppresses stale previews', async ({ state, label }) => {
  const { options, requests } = setup()
  options.release = { ...release, state, detail: state === 'failed' ? 'The build failed.' : '' }
  options.app = { ...app, active_release: state === 'unhealthy' ? 'r1' : undefined, history: [options.release],
    pending_release: state === 'building' ? 'r1' : undefined, status: state, healthy: false,
    preview: { release_id: 'r1', ready: true, icon: true } }
  show(<HostingApp sandboxId="web" releaseId="r1" />)
  await screen.findByText('Steps')
  expect(document.querySelector('.hd-heading .hd-state')?.textContent).toBe(label)
  expect(requests.filter((url) => url.endsWith('/preview'))).toEqual([])
  if (state === 'building') expect(screen.queryByText('Deploy again')).toBeNull()
  if (state === 'failed') expect(screen.getByText('The build failed.')).toBeTruthy()
})

it('shows only this release’s runtime output and wraps the full branch', async () => {
  const { options, requests } = setup()
  const ref = 'feature/' + 'delivery-'.repeat(24) + 'final'
  options.release = { ...release, ref }
  options.app = { ...app, history: [options.release] }
  show(<HostingApp sandboxId="web" releaseId="r1" />)
  expect((await screen.findByText('Serving')).closest('[data-ph-block]')).toBeTruthy()
  expect(screen.getByText(ref)).toBeTruthy()
  expect(screen.queryByText(/shell-other|tenant-other|older release/)).toBeNull()
  expect(screen.getByLabelText('Selected').textContent).toBe('deployments / release r1')
  const url = new URL(requests.find((path) => path.includes('/logs/history'))!, session.base)
  expect(url.searchParams.get('from')).toBe(release.created_at.replace('Z', '.000Z'))
  expect(url.searchParams.get('filter')).toContain('release r1')
})

it.each([true, false])('puts only this worker release’s output above the steps (active %s)', async (current) => {
  const { options, requests } = setup()
  options.release = { ...release, worker: true, state: current ? 'live' : 'retired' }
  options.app = { ...app, worker: true, active_release: current ? 'r1' : 'r2', history: [options.release] }
  show(<HostingApp sandboxId="web" releaseId="r1" />)
  const line = await screen.findByText('Serving')
  const output = screen.getByRole('region', { name: 'Runtime output' })
  expect(output.contains(line)).toBe(true)
  expect(line.closest('[data-ph-block]')).toBeTruthy()
  expect(output.compareDocumentPosition(screen.getByText('Steps')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  expect(screen.queryByText(/shell-other|tenant-other|older release/)).toBeNull()
  expect(screen.queryByText('Serves')).toBeNull()
  expect(requests.filter((path) => path.includes('/logs/history'))).toHaveLength(1)
})

it('searches logs in memory, filters errors and does not expose shell or foreign rows', async () => {
  const { requests } = setup()
  show(<HostingApp sandboxId="web" search={{ tab: 'logs' }} />)
  await screen.findByText('Serving')
  expect(screen.queryByText(/shell-other|tenant-other/)).toBeNull()
  fireEvent.click(screen.getByText('Errors only'))
  expect(screen.queryByText('Serving')).toBeNull()
  expect(screen.getByText('older release')).toBeTruthy()
  fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'local-only' } })
  expect(screen.getByText('No matching lines.')).toBeTruthy()
  expect(requests.join(' ')).not.toContain('local-only')
})

it('keeps worker output and removes public controls when log history is off', async () => {
  const { options } = setup()
  options.app = { ...app, worker: true }
  options.appLines = false
  show(<HostingApp sandboxId="web" />)
  await screen.findByText('Log history is off for this instance.')
  expect(screen.getByText('Output')).toBeTruthy()
  expect(screen.queryByText('Domains')).toBeNull()
  expect(screen.queryByText('shop.example.test')).toBeNull()
})

it('opens the editable worker commands from Settings and keeps the service private', async () => {
  vi.stubGlobal('EventSource', class extends EventTarget { close() {} })
  const { options } = setup()
  options.release = { ...release, kind: 'workspace', worker: true, build: 'npm ci', start: 'node worker.js' }
  options.app = { ...app, worker: true, history: [options.release] }
  show(<HostingApp sandboxId="web" search={{ tab: 'settings' }} />)
  fireEvent.click(await screen.findByText('Edit and deploy'))
  const command = await screen.findByDisplayValue('node worker.js')
  expect(screen.getByDisplayValue('npm ci')).toBeTruthy()
  fireEvent.change(command, { target: { value: 'node queue.js' } })
  expect(screen.getByDisplayValue('node queue.js')).toBeTruthy()
  expect(screen.queryByText('Unused port')).toBeNull()
  expect(screen.queryByText('HTTP port')).toBeNull()
})

it('keeps the stopped machine readable without an empty chart or a live stream', async () => {
  const { options, requests } = setup()
  options.status = 'SANDBOX_STATUS_STOPPED'
  show(<HostingApp sandboxId="web" search={{ tab: 'load' }} />)
  await screen.findByText('Load is available while the machine is running.')
  expect(screen.getByText('Stopped')).toBeTruthy()
  expect(document.querySelector('.hosting-chart')).toBeNull()
  expect(requests.some((url) => url.includes('/stats/stream'))).toBe(false)
})

it.each([3, 4])('keeps production domains read-only for role %i', async (role) => {
  session.role = role
  const { options, requests } = setup()
  options.production = false
  show(<HostingApp sandboxId="web" search={{ tab: 'domains' }} />)
  await screen.findByText('DNS verified')
  expect(screen.getByLabelText('Selected').textContent).toBe('domains / Storefront')
  expect(screen.queryByText('Add or change domains')).toBeNull()
  expect(screen.queryByText('Variables')).toBeNull()
  expect(requests.some((path) => path.endsWith('/variables'))).toBe(false)
})

it('moves focus to Used by when entering the database through Connect', async () => {
  session.hash = 'connect'
  const scroll = vi.fn()
  const original = HTMLElement.prototype.scrollIntoView
  HTMLElement.prototype.scrollIntoView = scroll
  try {
    setup()
    show(<HostingDatabase databaseId="db1" />)
    const heading = await screen.findByRole('heading', { name: 'Used by' })
    expect(heading.id).toBe('connect')
    expect(document.activeElement).toBe(heading)
    expect(scroll).toHaveBeenCalledWith({ block: 'start' })
  } finally {
    HTMLElement.prototype.scrollIntoView = original
  }
})

it.each([3, 4])('does not connect or inspect a protected database as role %i', async (role) => {
  session.role = role
  const { options, requests } = setup()
  options.production = false
  show(<HostingDatabase databaseId="db1" />)
  await screen.findByText('You need connection access to view data.')
  expect(screen.queryByText('From your computer')).toBeNull()
  expect(screen.queryByLabelText('Refresh data')).toBeNull()
  expect(requests.filter((path) => path.endsWith('/inspect'))).toEqual([])
})

it('requires the database name and restores the existing confirmation flow on cancel', async () => {
  const { requests } = setup()
  show(<HostingDatabase databaseId="db1" tab="settings" />)
  fireEvent.click(await screen.findByRole('button', { name: 'Delete database' }))
  const confirm = screen.getByRole('button', { name: 'Delete database' }) as HTMLButtonElement
  expect(confirm.disabled).toBe(true)
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'orders' } })
  expect(confirm.disabled).toBe(false)
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.queryByRole('textbox')).toBeNull()
  expect(requests.some((url) => url.endsWith('/db1'))).toBe(false)
})

it('drops the previous app and breadcrumb before a new organization can respond with the same id', async () => {
  const { options } = setup()
  const { rerender } = show(<HostingApp sandboxId="web" />)
  await screen.findAllByText('Add delivery dates')
  expect(screen.getByLabelText('Selected').textContent).toBe('overview / Storefront')
  options.name = 'Next store'
  options.app = { ...app, history: [] }
  session.org = 'next'
  rerender()
  expect(document.body.textContent).not.toContain('Storefront')
  act(() => setActiveOrgId('next'))
  await screen.findByText('Next store')
  expect(screen.queryByText('Add delivery dates')).toBeNull()
  options.name = 'Other machine'
  session.base = 'https://other.example.test'
  rerender()
  expect(document.body.textContent).not.toContain('Next store')
  await waitFor(() => expect(screen.getByLabelText('Selected').textContent).toBe('overview / Other machine'))
})

it('identifies a failed update without portraying the serving release as failed', async () => {
  const { options } = setup()
  options.app = { ...app, history: [{ ...release, id: 'r2', state: 'failed' }, release] }
  show(<HostingApp sandboxId="web" />)
  const link = await screen.findByText('View failure')
  expect(link.getAttribute('href')).toBe('/hosting/apps/web/releases/r2')
  expect(document.querySelector('.hd-heading')?.textContent).toContain('LiveRelease r1')
})

it('names the release still serving while its replacement is building', async () => {
  const { options } = setup()
  options.app = { ...app, pending_release: 'r2', history: [{ ...release, id: 'r2', state: 'building' }, release] }
  show(<HostingApp sandboxId="web" />)
  await screen.findByText('Release r1 stays live')
  expect(document.querySelector('.hd-heading .hd-state')?.textContent).toBe('Building')
  expect(screen.queryByText('Roll back')).toBeNull()
})

it('reads a replaced release without borrowing the active screenshot or current address', async () => {
  const { options, requests } = setup()
  options.release = { ...release, id: 'r0', state: 'retired', commit_message: 'Previous checkout' }
  options.app = { ...app, history: [release, options.release], preview: { release_id: 'r1', ready: true, icon: false } }
  show(<HostingApp sandboxId="web" releaseId="r0" />)
  await screen.findByText('Previous checkout')
  expect(screen.getByText('Replaced')).toBeTruthy()
  expect(screen.queryByText('Serves')).toBeNull()
  expect(screen.queryByAltText('Active release screenshot')).toBeNull()
  expect(requests.filter((url) => url.endsWith('/preview'))).toEqual([])
})

it('keeps write actions off the release page for a viewer even if a capability advertises them', async () => {
  session.role = 4
  setup()
  show(<HostingApp sandboxId="web" releaseId="r1" />)
  await screen.findByText('Add delivery dates')
  expect(screen.getByText('Open Storefront')).toBeTruthy()
  expect(screen.queryByText(/Deploy again|Roll back/)).toBeNull()
})

it('shows the saved machine controls and private networking shortcuts without enabling unpublish for a viewer', async () => {
  session.role = 4
  setup()
  show(<HostingApp sandboxId="web" search={{ tab: 'settings' }} />)
  await screen.findByText('Private network')
  expect(screen.getByText('Network').getAttribute('href')).toBe('/deployments/sandboxes/web/network')
  expect(screen.getByText('Access settings').getAttribute('href')).toBe('/deployments/sandboxes/web/settings')
  expect(screen.queryByText(/Unpublish|Edit and deploy/)).toBeNull()
})

it('offers a retained database restore but no new connections until it is restored', async () => {
  const { options, requests } = setup()
  options.databases = [{ ...orders, status: 'retained', purge_after: new Date(Date.now() + 7200000).toISOString() }]
  show(<HostingDatabase databaseId="db1" tab="settings" />)
  await screen.findByRole('button', { name: 'Restore orders' })
  expect(screen.queryByText('Test connection')).toBeNull()
  expect(screen.queryByText('Delete database')).toBeNull()
  expect(requests.filter((path) => path.endsWith('/inspect'))).toEqual([])
})

it('shows an empty schema and drops the inspector when the service is no longer ready', async () => {
  const { options } = setup()
  const { reload } = show(<HostingDatabase databaseId="db1" />)
  await screen.findByText('No tables yet.')
  options.databases = [{ ...orders, status: 'provisioning' }]
  await reload()
  await screen.findByText('Data is available when the database is ready.')
  expect(screen.queryByText('From your computer')).toBeNull()
})

it('probes a ready database on request, with a safe retry after a failed probe', async () => {
  const { options, requests } = setup()
  options.fault = '/probe'
  show(<HostingDatabase databaseId="db1" tab="settings" />)
  await screen.findByText('Test connection')
  expect(requests.some((path) => path.endsWith('/probe'))).toBe(false)
  fireEvent.click(screen.getByText('Test connection'))
  await screen.findByText('Couldn’t reach this database.')
  options.fault = ''
  fireEvent.click(screen.getByText('Try again'))
  await screen.findByText('Connected')
  expect(document.body.innerHTML).not.toContain('private failure')
})

const pushPath = '/v1/hosting/apps/web/push-deploy'
const pushSettings = {
  instance_id: 'org', project_id: 'p', project_name: 'Shop', app_name: 'Shop API', environment_id: 'prod',
  active_release_id: 'r1', placement_id: 'placement-42', settings_digest: 'd'.repeat(64), revision: 7,
  enabled: false, can_edit: true, installation_id: '9007199254740993', repository_id: '9007199254740995',
  full_name: 'acme/shop', branch: 'main', port: 3000, other_port: 3001, build: 'npm run build', start: 'npm start',
  variable_names: ['DATABASE_URL', 'STRIPE_SECRET'], service_ids: ['db1'],
}
const pushOn = {
  ...pushSettings, enabled: true, revision: 8, enabled_by: 'Mira',
  events: [{ transition: 'served', sha: 'a'.repeat(40), at: release.live_at }],
}

function pushPage() {
  session.project = true
  return show(<HostingApp sandboxId="web" search={{ tab: 'settings' }} />)
}

const pushSwitch = () => screen.findByRole('switch', { name: /Deploy again on every push/ }) as Promise<HTMLButtonElement>
async function reviewPush() {
  fireEvent.click(await pushSwitch())
  const dialog = within(await screen.findByRole('dialog'))
  return {
    dialog,
    approve: dialog.getByRole('checkbox', { name: /I approve future Production deployments/ }) as HTMLInputElement,
    submit: dialog.getByRole('button', { name: 'Turn on deploys' }) as HTMLButtonElement,
  }
}

it.each([false, true])('makes no push request without the app capability (project %s)', async (project) => {
  const { requests, options } = setup()
  options.pushes = false
  if (project) {
    pushPage()
    await screen.findByRole('button', { name: 'Deploy on push, Coming soon' })
  } else {
    show(<HostingApp sandboxId="web" />)
    await screen.findByRole('heading', { name: 'Releases' })
  }
  expect(requests).not.toContain(pushPath)
  expect(screen.queryByText(/Deploy again on every push/)).toBeNull()
})

it.each([false, true])('shows the last push outcome per run with logs but no second toggle on Releases (project %s)', async (project) => {
  const { requests, options } = setup()
  session.project = project
  const event = { at: release.created_at, run_id: 'run', branch: 'main', sha: 'f'.repeat(40), release_id: 'r1' }
  options.push = () => Response.json({ ...pushOn, events: [
    { ...event, transition: 'retry', reason: 'checkout_busy', attempt: 2 },
    { ...event, transition: 'attempt', attempt: 1 },
    { ...event, run_id: 'older', release_id: 'pruned', transition: 'failed', reason: 'build_failed' },
  ] })
  show(<HostingApp sandboxId="web" search={project ? { tab: 'releases' } : {}} />)
  const runs = within(await screen.findByRole('region', { name: 'Push deployments' }))
  expect(runs.getByText('Serving release r1')).toBeTruthy()
  expect(runs.getByText('Waiting to retry · Attempt 2 · Waiting for a checkout slot')).toBeTruthy()
  expect(runs.getByText('Deployment failed · Build failed')).toBeTruthy()
  expect(runs.getAllByRole('listitem')).toHaveLength(2)
  expect(runs.getAllByText('main · ffffffff')).toHaveLength(2)
  expect(runs.getByRole('link', { name: 'Details and logs' }).getAttribute('href')).toBe('/hosting/apps/web/releases/r1')
  expect(requests.filter((path) => path === pushPath)).toHaveLength(1)
  expect(screen.queryByRole('switch', { name: /Deploy again on every push/ })).toBeNull()
  expect(screen.queryByText('STRIPE_SECRET')).toBeNull()
})

it('keeps Deploy on push disabled on gateways without the route (404)', async () => {
  const { requests } = setup()
  pushPage()
  const button = await screen.findByRole('button', { name: 'Deploy on push, Coming soon' })
  expect((button as HTMLButtonElement).disabled).toBe(true)
  fireEvent.click(button)
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(requests.filter((path) => path.includes('push-deploy'))).toEqual([pushPath])
})

it('requires explicit Production approval and sends only the reviewed push settings with exact decimal IDs', async () => {
  const { options, respond } = setup()
  options.push = (init) => Response.json(init.method === 'PUT' ? pushOn : {
    ...pushSettings, build: 'TOKEN=secret-value npm run build', variable_values: ['never-show-this'],
  })
  pushPage()
  const { dialog, approve, submit } = await reviewPush()
  expect(dialog.getByText(/GitHub write access to the branch means Production access/)).toBeTruthy()
  expect(dialog.getByText('DATABASE_URL, STRIPE_SECRET')).toBeTruthy()
  expect(dialog.getByText('Orders')).toBeTruthy()
  expect(dialog.getByText('TOKEN=[redacted] npm run build')).toBeTruthy()
  expect(document.body.textContent).not.toMatch(/never-show-this|secret-value/)
  expect(submit.disabled).toBe(true)
  fireEvent.submit(submit.form!)
  fireEvent.click(approve)
  fireEvent.change(dialog.getByLabelText('Branch'), { target: { value: 'feature/one' } })
  expect(approve.checked).toBe(false)
  expect(submit.disabled).toBe(true)
  fireEvent.change(dialog.getByLabelText('Branch'), { target: { value: 'main' } })
  expect(respond.mock.calls.filter(([url]) => url.endsWith(pushPath))).toHaveLength(1)
  fireEvent.click(approve)
  fireEvent.click(submit)
  await screen.findByText(/Approved by Mira.*Live.*aaaaaaaa/)
  expect((await pushSwitch()).getAttribute('aria-checked')).toBe('true')
  const calls = respond.mock.calls.filter(([url]) => url.endsWith(pushPath))
  expect(calls).toHaveLength(2)
  for (const [url, init] of calls) {
    expect(url).toBe(session.base + pushPath)
    expect(new Headers(init.headers).get('x-org-id')).toBe('org')
    expect(init).toMatchObject({ credentials: 'include', cache: 'no-store', redirect: 'error' })
  }
  const put = calls[1]![1]
  expect(put.method).toBe('PUT')
  expect(new Headers(put.headers).get('Content-Type')).toBe('application/json')
  expect(JSON.parse(String(put.body))).toEqual({
    enabled: true, expected_revision: 7, expected_active_release_id: 'r1', placement_id: 'placement-42',
    settings_digest: pushSettings.settings_digest, installation_id: '9007199254740993', repository_id: '9007199254740995',
    branch: 'main', port: 3000, other_port: 3001, confirm_production: true,
  })
})

it('requires explicit repository selection for an older push source, resolves its default branch and validates the port pair', async () => {
  const { options, respond } = setup()
  options.permissions.push('agents.read')
  options.push = (init) => Response.json(init.method === 'PUT' ? { ...pushOn, revision: 1, branch: 'production', other_port: 4000 } : {
    ...pushSettings, revision: 0, installation_id: undefined, repository_id: undefined, branch: '', other_port: 0,
  })
  pushPage()
  const { dialog, approve, submit } = await reviewPush()
  expect(approve.disabled).toBe(true)
  fireEvent.click(await dialog.findByRole('button', { name: 'Select acme/shop' }))
  expect((dialog.getByLabelText('Branch') as HTMLInputElement).value).toBe('production')
  expect((dialog.getByLabelText('Second port') as HTMLInputElement).value).toBe('3001')
  for (const value of ['3000', '8080', '7', '65536', '3e3']) {
    fireEvent.change(dialog.getByLabelText('Second port'), { target: { value } })
    expect(approve.disabled).toBe(true)
  }
  fireEvent.change(dialog.getByLabelText('Second port'), { target: { value: '4000' } })
  fireEvent.click(approve)
  fireEvent.click(submit)
  await screen.findByText(/Approved by Mira/)
  const repos = respond.mock.calls.find(([url]) => url.endsWith('/ListGitHubRepositories'))![1]
  expect(JSON.parse(String(repos.body))).toMatchObject({ installationId: '9007199254740993', tenantId: 'org', query: 'acme/shop' })
  expect(new Headers(repos.headers).get('x-tenant-id')).toBe('org')
  expect(new Headers(repos.headers).get('x-org-id')).toBe('org')
  const put = respond.mock.calls.find(([url, init]) => url.endsWith(pushPath) && init.method === 'PUT')![1]
  expect(JSON.parse(String(put.body))).toMatchObject({
    expected_revision: 0, installation_id: '9007199254740993', repository_id: '9007199254740995',
    branch: 'production', other_port: 4000, confirm_production: true,
  })
})

it('lets an admin look up a renamed push source without deriving IDs from the pasted URL', async () => {
  session.role = 2
  const { options, respond } = setup()
  options.permissions.push('agents.read')
  options.push = () => Response.json({ ...pushSettings, full_name: 'acme/before', repository_id: undefined })
  pushPage()
  const { dialog, approve } = await reviewPush()
  fireEvent.click(await dialog.findByRole('combobox', { name: 'Repository' }))
  const search = await screen.findByLabelText('Search repositories')
  fireEvent.change(search, { target: { value: 'https://github.com/acme/shop' } })
  const select = await screen.findByRole('option', { name: /shop Public/ })
  expect(approve.disabled).toBe(true)
  fireEvent.click(select)
  expect(dialog.getByText('acme/shop')).toBeTruthy()
  expect(dialog.getByText(/Repository 9007199254740995/)).toBeTruthy()
  expect(approve.disabled).toBe(false)
  fireEvent.change(dialog.getByLabelText('Branch'), { target: { value: 'main..test' } })
  expect(approve.disabled).toBe(true)
  expect(respond.mock.calls.some(([, init]) => init.method === 'PUT')).toBe(false)
})

it('browses scoped GitHub accounts for push approval and blocks unavailable private and unsafe numeric sources', async () => {
  const { options, respond } = setup()
  options.permissions.push('agents.read')
  options.push = () => Response.json({ ...pushSettings, installation_id: undefined, repository_id: undefined })
  pushPage()
  const { dialog, approve } = await reviewPush()
  fireEvent.click(await dialog.findByRole('combobox', { name: 'Repository' }))
  const accounts = within(await screen.findByRole('tablist', { name: 'GitHub account' }))
  expect(accounts.getAllByRole('tab')).toHaveLength(2)
  fireEvent.click(accounts.getByRole('tab', { name: 'tools' }))
  const locked = await screen.findByRole<HTMLButtonElement>('option', { name: /secret/ })
  expect(locked.disabled).toBe(true)
  expect(screen.queryByRole('option', { name: /rounded/ })).toBeNull()
  expect(screen.queryByRole('option', { name: /shop-copy/ })).toBeNull()
  expect(approve.disabled).toBe(true)
  fireEvent.click(screen.getByRole('option', { name: /demo/ }))
  expect(dialog.getByText(/Repository 9223372036854775807/)).toBeTruthy()
  expect(dialog.getByLabelText<HTMLInputElement>('Branch').value).toBe('stable')
  expect(approve.checked).toBe(false)
  expect(approve.disabled).toBe(false)
  await waitFor(() => expect(respond.mock.calls.some(([url, init]) => url.endsWith('/ListGitHubBranches') &&
    JSON.parse(String(init.body)).installationId === '9007199254740997')).toBe(true))
  expect(respond.mock.calls.some(([, init]) => init.method === 'PUT')).toBe(false)
})

it('reviews and replaces an enabled push rule with the exact selected repository, branch and fresh consent', async () => {
  const { options, respond } = setup()
  options.permissions.push('agents.read')
  options.push = (init) => Response.json(init.method === 'PUT' ? {
    ...pushOn, revision: 9, repository_id: '1', full_name: 'acme/shop-copy', branch: 'Team/Prod', other_port: 4000,
  } : pushOn)
  pushPage()
  fireEvent.click(await screen.findByRole('button', { name: 'Review settings' }))
  const dialog = within(await screen.findByRole('dialog'))
  const approve = dialog.getByRole<HTMLInputElement>('checkbox', { name: /I approve future Production/ })
  const save = dialog.getByRole<HTMLButtonElement>('button', { name: 'Save changes' })
  expect(save.disabled).toBe(true)
  fireEvent.click(approve)
  fireEvent.click(dialog.getByRole('button', { name: 'Change repository' }))
  expect(approve.checked).toBe(false)
  expect(approve.disabled).toBe(true)
  fireEvent.click(await dialog.findByRole('combobox', { name: 'Repository' }))
  fireEvent.change(await screen.findByLabelText('Search repositories'), { target: { value: 'copy' } })
  fireEvent.click(await screen.findByRole('option', { name: /shop-copy/ }))
  const search = respond.mock.calls.find(([url, init]) => url.endsWith('/ListGitHubRepositories') &&
    JSON.parse(String(init.body)).query === 'copy')![1]
  expect(JSON.parse(String(search.body))).toMatchObject({ tenantId: 'org', installationId: '9007199254740993' })
  const branch = dialog.getByLabelText<HTMLInputElement>('Branch')
  await waitFor(() => expect(Array.from(branch.list!.options, (option) => option.value)).toContain('Team/Prod'))
  const branches = respond.mock.calls.find(([url, init]) => url.endsWith('/ListGitHubBranches') &&
    JSON.parse(String(init.body)).repo === 'shop-copy')![1]
  expect(JSON.parse(String(branches.body))).toMatchObject({ tenantId: 'org', installationId: '9007199254740993', owner: 'acme' })
  expect(new Headers(branches.headers).get('x-org-id')).toBe('org')
  fireEvent.change(branch, { target: { value: 'Team/Prod' } })
  fireEvent.click(approve)
  fireEvent.change(dialog.getByLabelText('Second port'), { target: { value: '4000' } })
  expect(approve.checked).toBe(false)
  expect(save.disabled).toBe(true)
  fireEvent.click(approve)
  fireEvent.click(save)
  await screen.findByRole('switch', { name: /every push to Team\/Prod/ })
  const writes = respond.mock.calls.filter(([url, init]) => url.endsWith(pushPath) && init.method === 'PUT')
  expect(writes).toHaveLength(1)
  expect(JSON.parse(String(writes[0][1].body))).toEqual({
    enabled: true, expected_revision: 8, expected_active_release_id: 'r1', placement_id: 'placement-42',
    settings_digest: pushOn.settings_digest, installation_id: '9007199254740993', repository_id: '1',
    branch: 'Team/Prod', port: 3000, other_port: 4000, confirm_production: true,
  })
})

it('shows an approver and approval time on a read-only push rule without exposing commands', async () => {
  const { options, respond } = setup()
  options.permissions.push('members.read')
  options.push = () => Response.json({ ...pushOn, can_edit: false, enabled_at: release.created_at, enabled_by: 'user-7',
    start: 'keep-private' })
  pushPage()
  expect((await pushSwitch()).disabled).toBe(true)
  expect(screen.getByText(/Approved by Taylor/).querySelector('time')?.dateTime).toBe(release.created_at)
  expect(screen.queryByRole('button', { name: 'Review settings' })).toBeNull()
  expect(document.body.textContent).not.toContain('keep-private')
  expect(respond.mock.calls.some(([, init]) => init.method === 'PUT')).toBe(false)
})

it('disables an enabled push rule during a pending deployment using its revision alone, without GitHub', async () => {
  const { options, respond, requests } = setup()
  options.app = { ...app, pending_release: 'r2' }
  options.push = (init) => Response.json(init.method === 'PUT' ? { ...pushSettings, revision: 9 } : pushOn)
  pushPage()
  fireEvent.click(await pushSwitch())
  const dialog = within(await screen.findByRole('dialog'))
  expect(dialog.getByText(/Waiting runs are discarded/)).toBeTruthy()
  expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Review settings', hidden: true }).disabled).toBe(true)
  expect(respond.mock.calls.some(([, init]) => init.method === 'PUT')).toBe(false)
  fireEvent.click(dialog.getByRole('button', { name: 'Turn off' }))
  await waitFor(async () => expect((await pushSwitch()).getAttribute('aria-checked')).toBe('false'))
  const put = respond.mock.calls.find(([url, init]) => url.endsWith(pushPath) && init.method === 'PUT')![1]
  expect(JSON.parse(String(put.body))).toEqual({ enabled: false, expected_revision: 8 })
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(requests.some((path) => path.includes('GitHub'))).toBe(false)
  expect((await pushSwitch()).disabled).toBe(true)
})

it('leaves a cancelled push withdrawal unchanged and refetches a stale disable without GitHub', async () => {
  const { options, respond, requests } = setup()
  let reads = 0
  options.push = (init) => init.method === 'PUT'
    ? Response.json({ message: 'internal diagnostic' }, { status: 409 })
    : Response.json(++reads === 1 ? pushOn : { ...pushOn, revision: 9, branch: 'staging' })
  pushPage()
  fireEvent.click(await pushSwitch())
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }))
  expect(respond.mock.calls.some(([, init]) => init.method === 'PUT')).toBe(false)
  fireEvent.click(await pushSwitch())
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Turn off' }))
  await screen.findByText('Push settings changed. Review them again.')
  await screen.findByRole('switch', { name: /every push to staging/ })
  expect(reads).toBe(2)
  const puts = respond.mock.calls.filter(([, init]) => init.method === 'PUT')
  expect(puts).toHaveLength(1)
  expect(JSON.parse(String(puts[0][1].body))).toEqual({ enabled: false, expected_revision: 8 })
  expect(requests.some((path) => path.includes('GitHub'))).toBe(false)
  expect(document.body.textContent).not.toContain('internal diagnostic')
})

it('reloads after a push withdrawal returns only an acknowledgement for a vanished release', async () => {
  const { options, requests } = setup()
  let off = false
  options.push = (init) => {
    if (init.method === 'PUT') {
      off = true
      return Response.json({ enabled: false, can_edit: true, instance_id: '', revision: 9 })
    }
    return off ? new Response(null, { status: 404 }) : Response.json(pushOn)
  }
  pushPage()
  fireEvent.click(await pushSwitch())
  fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Turn off' }))
  await screen.findByRole('button', { name: 'Deploy on push, Coming soon' })
  await waitFor(() => expect(requests.filter((path) => path === pushPath)).toHaveLength(3))
  expect(screen.queryByRole('dialog')).toBeNull()
})

it.each([
  { enabled: false }, { revision: 7 }, { revision: 9 }, { branch: 'another' }, { other_port: 4001 },
  { placement_id: 'moved' }, { settings_digest: 'b'.repeat(64) }, { repository_id: '2' },
])('does not accept a mismatched push response as an approval (%j)', async (invalid) => {
  const { options, requests, respond } = setup()
  options.push = (init) => Response.json(init.method === 'PUT' ? { ...pushOn, ...invalid } : pushSettings)
  pushPage()
  const { approve, submit } = await reviewPush()
  fireEvent.click(approve)
  fireEvent.click(submit)
  await screen.findByText('Push settings changed. Review them again.')
  expect((await pushSwitch()).getAttribute('aria-checked')).toBe('false')
  expect(requests.filter((path) => path === pushPath)).toHaveLength(3)
  expect(respond.mock.calls.filter(([, init]) => init.method === 'PUT')).toHaveLength(1)
})

it('refetches push settings on a 409 and drops the old confirmation without replaying the write', async () => {
  const { options } = setup()
  let reads = 0
  let writes = 0
  options.push = (init) => {
    if (init.method === 'PUT') {
      writes++
      return Response.json({ error: 'private failure' }, { status: 409 })
    }
    return Response.json(++reads === 1 ? pushSettings : { ...pushSettings, revision: 9, branch: 'release' })
  }
  pushPage()
  const { approve, submit } = await reviewPush()
  fireEvent.click(approve)
  fireEvent.click(submit)
  await screen.findByText('Push settings changed. Review them again.')
  await screen.findByRole('switch', { name: /every push to release/ })
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(reads).toBe(2)
  expect(writes).toBe(1)
  expect((await reviewPush()).approve.checked).toBe(false)
})

it.each([
  { role: 3, production: true, can_edit: true },
  { role: 1, production: false, can_edit: true },
  { role: 2, production: true, can_edit: false },
])(
  'keeps push settings read-only when session, Production or rule permissions deny edits (%j)', async ({ role, production, can_edit }) => {
    const { options, requests } = setup()
    options.production = production
    session.role = role
    options.push = () => Response.json({ ...pushOn, can_edit })
    pushPage()
    const toggle = await pushSwitch()
    expect(toggle.disabled).toBe(true)
    expect(toggle.getAttribute('aria-checked')).toBe('true')
    expect(screen.getByText('Push deployments require an owner or admin.')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Review settings' })).toBeNull()
    fireEvent.click(toggle)
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.body.textContent).not.toContain('STRIPE_SECRET')
    expect(requests.filter((path) => path.endsWith(pushPath))).toHaveLength(1)
  },
)

it.each([[403, /not allowed/], [503, /Can't check access right now, try again/]] as const)(
  'explains a denied or unavailable push check (%s) without exposing the response', async (status, message) => {
    const { options } = setup()
    options.push = () => Response.json({ detail: 'private failure' }, { status })
    pushPage()
    await screen.findByText(message)
    expect(document.body.innerHTML).not.toContain('private failure')
    expect(screen.queryByRole('switch')).toBeNull()
  },
)

it.each([
  { repository_id: 42 }, { installation_id: '001' }, { repository_id: '9223372036854775808' }, { revision: -1 },
  { settings_digest: 'not-a-digest' }, { events: [{ at: release.created_at, transition: 'retry', sha: 'broken' }] },
  { events: Array(21).fill({ at: release.created_at, transition: 'retry' }) },
])(
  'does not accept ambiguous or invalid push identifiers (%j)', async (invalid) => {
    const { options } = setup()
    options.push = () => Response.json({ ...pushSettings, ...invalid })
    pushPage()
    await screen.findByText('Couldn’t check push settings. Try again.')
    expect(screen.queryByRole('switch')).toBeNull()
  },
)

it('never reads push settings for a worker', async () => {
  const { options, requests } = setup()
  options.app = { ...app, worker: true }
  pushPage()
  expect((await screen.findByRole('button', { name: 'Web apps only for now' }) as HTMLButtonElement).disabled).toBe(true)
  expect(requests).not.toContain(pushPath)
})

it.each([[403, /not allowed/], [503, /Can't check access right now, try again/]] as const)(
  'leaves a failed push update unconfirmed and displays a safe explanation (%s)', async (status, message) => {
    const { options, requests } = setup()
    options.push = (init) => init.method === 'PUT'
      ? Response.json({ detail: 'private failure' }, { status }) : Response.json(pushSettings)
    pushPage()
    const { approve, submit } = await reviewPush()
    fireEvent.click(approve)
    fireEvent.click(submit)
    await screen.findByText(message)
    expect((await pushSwitch()).getAttribute('aria-checked')).toBe('false')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.body.innerHTML).not.toContain('private failure')
    expect(requests.filter((path) => path === pushPath)).toHaveLength(3)
  },
)

it('refetches a stale push read once and tells the operator about the change', async () => {
  const { options } = setup()
  let reads = 0
  options.push = () => ++reads === 1 ? new Response(null, { status: 409 }) : Response.json(pushOn)
  pushPage()
  await screen.findByText('Push settings changed. Review them again.')
  expect((await pushSwitch()).getAttribute('aria-checked')).toBe('true')
  expect(reads).toBe(2)
})

it('drops an open push approval when the rule changes during a refresh', async () => {
  const { options, respond } = setup()
  options.push = () => Response.json(pushSettings)
  const { reload } = pushPage()
  const { approve } = await reviewPush()
  fireEvent.click(approve)
  options.push = () => Response.json({ ...pushSettings, events: pushOn.events })
  await reload()
  expect(approve.isConnected).toBe(true)
  expect(approve.checked).toBe(true)
  options.push = () => Response.json({ ...pushSettings, settings_digest: 'e'.repeat(64) })
  await reload()
  await screen.findByText('Push settings changed. Review them again.')
  expect(screen.queryByRole('dialog')).toBeNull()
  expect((await reviewPush()).approve.checked).toBe(false)
  expect(respond.mock.calls.some(([, init]) => init.method === 'PUT')).toBe(false)
})

it('aborts an in-flight push write when the organization changes', async () => {
  const { options } = setup()
  let signal: AbortSignal | undefined
  let complete!: (response: Response) => void
  options.push = (init) => {
    if (init.method !== 'PUT') return Response.json(pushSettings)
    signal = init.signal!
    return new Promise<Response>((resolve) => { complete = resolve })
  }
  const { client } = pushPage()
  const { approve, submit } = await reviewPush()
  fireEvent.click(approve)
  fireEvent.click(submit)
  await waitFor(() => expect(signal?.aborted).toBe(false))
  act(() => setActiveOrgId('another-organization'))
  expect(signal?.aborted).toBe(true)
  await act(async () => complete(Response.json(pushOn)))
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByRole('switch')).toBeNull()
  expect(JSON.stringify(client.getQueriesData({ queryKey: ['hosting-push-deploy'] }))).not.toContain('enabled_by')
})

it.each([
  { project_id: 'different' }, { instance_id: 'another' }, { environment_id: 'elsewhere' }, { active_release_id: 'old' },
])('suppresses mismatched push settings before showing a source or controls (%j)', async (mismatch) => {
  const { options } = setup()
  options.push = () => Response.json({ ...pushOn, ...mismatch, enabled_by: 'Another tenant' })
  pushPage()
  await screen.findByText('Push settings changed. Review them again.')
  expect(screen.queryByRole('switch')).toBeNull()
  expect(document.body.textContent).not.toContain('Another tenant')
})

it('keeps Production settings read-only for a member and never opens the terminal or variable editor', async () => {
  session.project = true
  session.role = 3
  const { options, requests } = setup()
  options.production = false
  show(<HostingApp sandboxId="web" search={{ tab: 'settings' }} />)
  await screen.findByText('You can look, not change.')
  expect(screen.getByLabelText('Selected').textContent).toContain('Shop API')
  expect(screen.getByText('Only owners and admins can deploy to Production.')).toBeTruthy()
  await screen.findByRole('button', { name: 'Deploy on push, Coming soon' })
  for (const name of [/Shell.*Owners only/, /Variables.*Owners only/, 'Change', 'Remove', 'Resize', /Deploy on push, Coming soon/]) {
    const button = screen.getByRole('button', { name }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    fireEvent.click(button)
  }
  expect(screen.queryByRole('link', { name: 'Shell' })).toBeNull()
  expect(screen.queryByRole('dialog')).toBeNull()
  const search = screen.getByRole('searchbox', { name: 'Filter settings' })
  fireEvent.change(search, { target: { value: 'pOrT' } })
  expect(screen.getByText('Networking')).toBeTruthy()
  expect(screen.getByText('Port')).toBeTruthy()
  expect(screen.queryByText('Deploy on push')).toBeNull()
  expect(requests.some((path) => /shell|variables/.test(path))).toBe(false)
  expect(document.body.textContent).not.toMatch(/[€$£]|Monthly estimate/)
})

it.each(['variables', 'shell'] as const)('guards the %s URL in Production even when the old loose list grants editing', async (tab) => {
  session.project = true
  const { options, requests } = setup()
  options.production = false
  options.stalePlacement = true
  show(<HostingApp sandboxId="web" search={{ tab }} />)
  await screen.findByText('You can look, not change.')
  expect(screen.queryByRole('region', { name: 'Sandbox terminal' })).toBeNull()
  expect(screen.queryByText('Add variable')).toBeNull()
  expect(requests.some((url) => /shell|variables/.test(url))).toBe(false)
})

it('keeps release steps in the project with owner-only deployment actions', async () => {
  session.project = true
  const { requests } = setup()
  show(<HostingApp sandboxId="web" search={{ tab: 'releases' }} />)
  const steps = await screen.findByRole('button', { name: 'Steps for release r1' })
  fireEvent.click(steps)
  expect(steps.getAttribute('aria-expanded')).toBe('true')
  expect(screen.getByText('Build logs')).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Deploy again' })).toBeTruthy()
  expect(requests.some((path) => path.endsWith('/logs'))).toBe(false)
  expect(screen.getByRole('link', { name: 'Orders' }).getAttribute('href')).toBe('/hosting/databases/db1')
  fireEvent.keyDown(window, { key: 'Escape' })
  expect(session.navigate).toHaveBeenCalledWith(expect.objectContaining({
    to: '/hosting/$project/production', params: { project: 'shop' },
    state: { hostingReturn: expect.objectContaining({ resource: 'app/web', project: 'p' }) },
  }))
})

it('opens sandbox settings for a member without opening a terminal on the default tab', async () => {
  session.role = 3
  const { options, requests } = setup()
  options.sandbox = true
  options.production = false
  show(<ProductionPage slug="shop" search={{ sandbox: 'web' }} />)
  await screen.findByText('You can look, not change.')
  expect(screen.queryByRole('link', { name: 'Shell' })).toBeNull()
  expect(screen.queryByRole('region', { name: 'Sandbox terminal' })).toBeNull()
  expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(true)
  expect((screen.getByRole('combobox', { name: 'Stop when idle' }) as HTMLButtonElement).disabled).toBe(true)
  expect(requests.some((url) => url.includes('shell'))).toBe(false)
})

it('refreshes the project snapshot immediately after a confirmed sandbox deletion', async () => {
  const { options, requests, respond } = setup()
  options.sandbox = true
  show(<ProductionPage slug="shop" search={{ sandbox: 'web', tab: 'settings' }} />)
  const button = await screen.findByRole('button', { name: 'Delete' }) as HTMLButtonElement
  await waitFor(() => expect(button.disabled).toBe(false))
  fireEvent.click(button)
  const dialog = await screen.findByRole('alertdialog')
  expect(requests.some((url) => url.endsWith('/TerminateSandbox'))).toBe(false)
  fireEvent.click(within(dialog).getByRole('button', { name: 'Delete sandbox' }))
  await waitFor(() => expect(session.navigate).toHaveBeenCalledWith(expect.objectContaining({
    to: '/hosting/$project/production', params: { project: 'shop' },
  })))
  const write = respond.mock.calls.find(([url]) => url.endsWith('/TerminateSandbox'))?.[1]
  expect(new Headers(write?.headers).get('x-org-id')).toBe('org')
  expect(JSON.parse(String(write?.body))).toEqual({ tenantId: 'org', sandboxId: 'web' })
  expect(requests.filter((url) => url.endsWith('/environments/production'))).toHaveLength(2)
})

it('renders Output without Domains for a worker in a project', async () => {
  session.project = true
  const { options } = setup()
  options.app = { ...app, worker: true, history: [{ ...release, worker: true }] }
  show(<HostingApp sandboxId="web" />)
  const nav = within(await screen.findByRole('navigation', { name: 'Sections' }))
  expect(nav.getByRole('link', { name: 'Output' })).toBeTruthy()
  expect(nav.queryByText('Domains')).toBeNull()
  expect(await screen.findByRole('button', { name: 'Redeploy' })).toBeTruthy()
})

it.each(['postgres', 'redis'] as const)('does not submit Coming soon tabs or reveal database strings for %s', async (kind) => {
  session.project = true
  const { options, requests } = setup()
  options.databases = [{ ...orders, kind, linked_apps: ['web'] }]
  show(<HostingDatabase databaseId="db1" tab="connect" />)
  await screen.findByText('From your computer')
  const nav = within(screen.getByRole('navigation', { name: 'Sections' }))
  const before = requests.length
  for (const name of ['Query', 'Backups', 'Usage']) {
    if (name === 'Query' && kind === 'redis') {
      expect(nav.queryByText(name)).toBeNull()
      continue
    }
    const choice = nav.getByRole('button', { name: name + ' Coming soon' }) as HTMLButtonElement
    expect(choice.disabled).toBe(true)
    fireEvent.click(choice)
  }
  expect(requests).toHaveLength(before)
  expect(requests.some((url) => /inspect|query|backups|usage/.test(url))).toBe(false)
  expect(document.body.textContent).toContain('evs database connect orders')
  expect(document.body.textContent).not.toMatch(/(redis|postgres):\/\/|[€$£]/)
})

it('explains why a database still in use cannot be deleted', async () => {
  session.project = true
  const { options, requests } = setup()
  options.databases = [{ ...orders, linked_apps: ['web'] }]
  show(<HostingDatabase databaseId="db1" tab="settings" />)
  await screen.findByText('Disconnect all saved and live links first.')
  expect((screen.getByRole('button', { name: 'Delete' }) as HTMLButtonElement).disabled).toBe(true)
  expect(screen.queryByText('Delete database')).toBeNull()
  expect(requests.some((url) => /inspect|probe/.test(url))).toBe(false)
  expect(document.body.textContent).not.toMatch(/[€$£]|Monthly estimate/)
})






