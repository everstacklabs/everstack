// @vitest-environment jsdom
import { setActiveOrgId } from '@/lib/active-org'
import { HostingRedesign } from '@/lib/hosting-redesign'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { canViewPath } from '@/hooks/auth/use-my-access'
import { hostingAccess } from './use-hosting-access'
import { hostingInfo } from './map-facts'
import { PAGE_SIZE, useHostingMap } from './use-hosting-map'

const context = vi.hoisted(() => ({
  base: '', sites: vi.fn(), capability: vi.fn(), agents: vi.fn(), configs: vi.fn(),
  deployments: vi.fn(), issues: vi.fn(), workspaces: vi.fn(),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => context.base }))
vi.mock('@/server/sites', () => ({ getHostingCapabilities: context.capability, listAllSites: context.sites }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: 'same-org', role: 1 }] } } }),
}))
vi.mock('@/hooks/auth', () => import('@/hooks/auth/use-auth'))
vi.mock('@/server/agents', () => ({ listAgents: context.agents, AgentMode: { UNSPECIFIED: 0 } }))
vi.mock('@/server/agent-deployments', () => ({ listDeployments: context.deployments }))
vi.mock('@/server/storage', () => ({ listStorageConfigs: context.configs }))
vi.mock('@/server/issues', () => ({ listIssues: context.issues }))
vi.mock('@/server/organizations', () => ({ listWorkspaces: context.workspaces }))

const http = vi.fn<(url: string, options: RequestInit) => Promise<Response>>()
const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } })

function show(cache = client(), detail?: Parameters<typeof useHostingMap>[1]) {
  return renderHook((page: number) => useHostingMap(page, detail), {
    initialProps: 0,
    wrapper: ({ children }) => <QueryClientProvider client={cache}><HostingRedesign value={true}>{children}</HostingRedesign></QueryClientProvider>,
  })
}

beforeEach(() => {
  context.base = 'https://first.example.test'
  context.capability.mockResolvedValue({ hostingEnabled: true })
  context.sites.mockImplementation(async () => [{ id: 'same-site', slug: new URL(context.base).hostname }])
  context.agents.mockImplementation(async () => ({
    agents: [{ id: 'agent', name: context.base, model: 'anthropic/example', enabled: true }],
  }))
  context.configs.mockImplementation(async () => ({ configs: [{ id: 'bucket', bucket: context.base, enabled: true }] }))
  context.deployments.mockImplementation(async () => ({
    deployments: context.base.includes('first') ? [{ agentId: 'agent', status: 'active' }] : [],
  }))
  context.issues.mockImplementation(async () => ({ total: context.base.includes('first') ? 2 : 1, truncated: false }))
  context.workspaces.mockImplementation(async () => ({ workspaces: [{ name: new URL(context.base).hostname }] }))
  vi.stubGlobal('fetch', http)
})
afterEach(() => {
  cleanup()
  setActiveOrgId(null)
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})

function serve(
  { total = 1, enabled = true, databases = true, fail = '', wait = 0, lost = 0 } = {},
  beforeRead?: (url: string) => Promise<void> | undefined,
  status?: (id: string) => unknown,
  machine?: { id: string; tenantId: string },
) {
  let active = 0
  const metrics = { peak: 0, ids: [] as string[] }
  http.mockImplementation(async (url, options) => {
    const origin = context.base
    if (beforeRead) await beforeRead(url)
    if (url.endsWith('/hosting/capabilities')) return Response.json({ enabled: false })
    if (url === '/api/access/me') return Response.json({ enforced: false, permissions: [] })
    if (url.endsWith('/GetSandboxInstance')) {
      const { sandboxId } = JSON.parse(String(options.body))
      return Response.json({ instance: { id: sandboxId, name: 'Machine', status: 'SANDBOX_STATUS_RUNNING', ...machine } })
    }
    if (url.endsWith('/ListSandboxInstances')) {
      const { offset, limit } = JSON.parse(String(options.body))
      return Response.json({
        instances: Array.from({ length: Math.min(total - offset, limit) }, (_, i) => ({
          id: String(offset + i), name: new URL(origin).hostname, status: 'SANDBOX_STATUS_RUNNING',
        })),
        total,
      })
    }
    if (url.endsWith('app-services?capabilities=1')) return Response.json({ enabled: databases })
    if (url.endsWith('/app-services')) return Response.json({
      services: [{ name: new URL(origin).hostname, id: 'db', linked_apps: ['0'], kind: 'postgres', status: 'ready' }],
      storage_gib: 1, limit: 3,
    })
    if (lost && url.endsWith('/0/app?capabilities=1')) return Response.json({}, { status: lost })
    if (url.endsWith('app?capabilities=1')) return Response.json({ enabled })
    const id = url.match(/instances\/(\d+)\/app\?limit=1$/)?.[1]
    if (!id) throw new Error('Unexpected request')
    metrics.ids.push(id)
    metrics.peak = Math.max(metrics.peak, ++active)
    if (wait) await new Promise((done) => setTimeout(done, wait))
    active--
    if (id === fail) return Response.json({ error: 'private response' }, { status: 500 })
    if (status) return Response.json(status(id))
    return Response.json({ published: true, healthy: true, url: origin, revision: 1, keep_running: true })
  })
  return metrics
}

it('refreshes pending previews only, stopping on success or after a bounded wait', async () => {
  vi.useFakeTimers()
  let ready = false
  const metrics = serve({ total: 3 }, undefined, (id) => ({
    published: true, healthy: true, status: 'live', active_release: 'active',
    preview: id === '0' ? undefined : { release_id: 'active', ready: id === '1' && ready, icon: false },
  }))
  const { result } = show()
  const tick = async (ms: number) => {
    await act(async () => { await vi.advanceTimersByTimeAsync(ms) })
  }
  for (let i = 0; i < 10 && !result.current.map.apps.length; i++) await tick(100)
  expect(metrics.ids).toEqual(['0', '1', '2'])
  expect(result.current.map.apps.every((app) => !app.preview)).toBe(true)
  ready = true
  await tick(5_100)
  expect(result.current.map.apps[1].preview).toEqual({ releaseId: 'active', ready: true, icon: false })
  expect(metrics.ids).toEqual(['0', '1', '2', '1', '2'])
  await tick(600_000)
  expect(metrics.ids.filter((id) => id === '2')).toHaveLength(11)
  expect(metrics.ids.filter((id) => id !== '2')).toEqual(['0', '1', '1'])
})

it('bounds a 50-sandbox instance, isolates one failure and requests only the next page', async () => {
  const metrics = serve({ total: 50, wait: 10, fail: '2' })
  const { result, rerender } = show()
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.total).toBe(50)
  expect(metrics.peak).toBe(3)
  expect(metrics.ids).toHaveLength(PAGE_SIZE)
  expect(result.current.map.apps).toHaveLength(PAGE_SIZE - 1)
  expect(result.current.map.sandboxes).toMatchObject([{ sandbox: { id: '2' }, failed: true }])
  expect(result.current.map.apps[0].databases[0].id).toBe('db')
  rerender(1)
  await waitFor(() => expect(result.current.map.apps).toHaveLength(PAGE_SIZE))
  expect(result.current.map.apps[0].id).toBe(String(PAGE_SIZE))
  expect(metrics.ids).toHaveLength(2 * PAGE_SIZE)
  expect(result.current.map.apps[0].databases).toEqual([])
})

it.each([404, 503])('keeps the rest of the page when the first capability read fails with %i', async (lost) => {
  const metrics = serve({ total: 3, fail: '0', lost })
  const { result } = show()
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(metrics.ids).toEqual(['0', '1', '2'])
  expect(result.current.map.apps.map((app) => app.id)).toEqual(['1', '2'])
  expect(result.current.map.sandboxes[0].failed).toBe(true)
  expect(http.mock.calls.filter(([url]) => url.endsWith('/app?capabilities=1'))).toHaveLength(2)
})

it('only offers running, deployable sandboxes with a successful status check', async () => {
  context.capability.mockResolvedValue({ hostingEnabled: false })
  http.mockImplementation(async (url) => {
    if (url === '/api/access/me') return Response.json({ enforced: false })
    if (url.endsWith('/ListSandboxInstances')) return Response.json({
      instances: [
        { id: 'ready', status: 'running' },
        { id: 'offline', status: 'stopped' },
        { id: 'private', status: 'running', config: { network_mode: 'deny' } },
        { id: 'busy', status: 'running' },
        { id: 'failed', status: 'running' },
      ],
      total: 5,
    })
    if (url.endsWith('/hosting/capabilities')) return Response.json({ enabled: false })
    if (url.includes('capabilities=1')) return Response.json({ enabled: url.includes('/instances/') })
    if (url.includes('/failed/')) return Response.json({}, { status: 503 })
    return Response.json({ published: false, pending_release: url.includes('/busy/') ? 'pending' : undefined })
  })
  const { result } = show()
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.targets.map((box) => box.id)).toEqual(['ready'])
  expect(result.current.running).toBe(4)
})

it('keeps same-id resources and capability decisions separate across instances', async () => {
  serve()
  const { result, rerender } = show()
  await waitFor(() => expect(result.current.map.apps[0]?.host).toBe(new URL(context.base).hostname))
  await waitFor(() => expect(result.current.map.agents[0]?.status).toBe('Live'))
  expect(result.current.issues?.count).toBe(2)
  context.base = 'https://second.example.test'
  rerender(0)
  expect(JSON.stringify(result.current.map)).not.toContain('first.example.test')
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.map.apps[0]?.host).toBe(new URL(context.base).hostname)
  expect(result.current.map.databases[0].name).toBe('second.example.test')
  expect(result.current.map.sites[0].slug).toBe('second.example.test')
  expect(hostingInfo(result.current).sites).toBe(true)
  expect(result.current.map.agents[0]).toMatchObject({ name: context.base, status: 'On demand' })
  expect(result.current.map.buckets[0].name).toBe(context.base)
  expect(result.current.instanceName).toBe('second.example.test')
  expect(result.current.issues?.count).toBe(1)
  expect(context.capability).toHaveBeenCalledTimes(2)
})

it('aborts the active page and never starts queued requests after leaving', async () => {
  const metrics = serve({ total: 50, wait: 100 })
  const { unmount } = show()
  await waitFor(() => expect(metrics.ids).toHaveLength(3))
  unmount()
  await act(async () => { await new Promise((done) => setTimeout(done, 150)) })
  expect(metrics.ids).toHaveLength(3)
  for (const [url, options] of http.mock.calls) {
    if (url.includes('app?limit=')) expect(options.signal?.aborted).toBe(true)
  }
})

it('keeps sandboxes visible without reading disabled resources', async () => {
  context.capability.mockResolvedValue({ hostingEnabled: false })
  const metrics = serve({ enabled: false, databases: false })
  const { result } = show()
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.appsOff).toBe(true)
  expect(result.current.sitesOff).toBe(true)
  expect(result.current.map.sandboxes).toHaveLength(1)
  expect(metrics.ids).toEqual([])
  expect(context.sites).not.toHaveBeenCalled()
  expect(http.mock.calls.some(([url]) => url.endsWith('/app-services'))).toBe(false)
})

it('keeps the database catalog and Sites available without any sandboxes', async () => {
  serve({ total: 0 })
  const { result } = show()
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.map.databases).toHaveLength(1)
  expect(result.current.map.sites).toHaveLength(1)
  expect(http.mock.calls.some(([url]) => url.includes('/instances/'))).toBe(false)
})

it.each(['app', 'database', 'read-only database'])('keeps unrelated app probes out of project %s pages', async (kind) => {
  const metrics = serve({ total: 5 })
  const project = {
    name: 'Project', sites: false, databases: false, stores: [], jobs: [], variables: [], domains: [],
    deployments: [{ id: '2', name: 'Web' }],
  }
  const { result } = show(client(), { project, appId: kind === 'app' ? '2' : undefined, readOnly: kind === 'read-only database' })
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.loading).toBe(false)
  expect(metrics.ids).toEqual(kind === 'database' ? ['2'] : [])
  if (kind === 'read-only database') expect(result.current.total).toBeUndefined()
  expect(http.mock.calls.some(([url]) => url.endsWith('/ListSandboxInstances'))).toBe(false)
  expect(http.mock.calls.some(([url]) => url.endsWith('/GetSandboxInstance'))).toBe(kind === 'database')
  if (kind === 'database') {
    expect(result.current.map.apps[0]?.name).toBe('Web')
    expect(result.current.total).toBe(1)
  }
})

it.each([{ id: '3', tenantId: 'same-org' }, { id: '2', tenantId: 'other' }])(
  'does not probe mismatched project machines %#', async (machine) => {
    setActiveOrgId('same-org')
    const metrics = serve({}, undefined, undefined, machine)
    const project = {
      name: 'Project', sites: false, databases: false, stores: [], jobs: [], variables: [], domains: [],
      deployments: [{ id: '2', name: 'Web' }],
    }
    const { result } = show(client(), { project, connections: true })
    await waitFor(() => expect(result.current.inventoryError).toBe(true))
    expect(result.current.map.apps).toHaveLength(0)
    expect(metrics.ids).toEqual([])
    const request = http.mock.calls.find(([url]) => url.endsWith('/GetSandboxInstance'))
    expect(new Headers(request?.[1].headers).get('x-org-id')).toBe('same-org')
    expect(JSON.parse(String(request?.[1].body))).toMatchObject({ sandboxId: '2', tenantId: 'same-org' })
  },
)

it('only offers databases in the project or already linked to the open app', async () => {
  serve()
  const project = {
    name: 'Project', sites: false, databases: true, stores: [{ id: 'inside', name: 'Orders' }],
    jobs: [], variables: [], domains: [], deployments: [{ id: '0', name: 'Web' }],
  }
  const { result } = show(client(), { project, appId: '0' })
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.access.create).toBe(false)
  expect(result.current.scope.editDatabase('inside')).toBe(true)
  expect(result.current.scope.editDatabase('db')).toBe(true)
  expect(result.current.scope.editDatabase('outside')).toBe(false)
})

it('shows a Sites shortcut for existing sites, and hides partial DNS counts in the shell', async () => {
  serve({ total: 50 })
  context.sites.mockResolvedValueOnce([])
  const { result } = show()
  await waitFor(() => expect(result.current.refreshing).toBe(false))
  expect(result.current.showSites).toBe(true)
  expect(hostingInfo(result.current)).toMatchObject({
    sites: false, databases: true, waiting: undefined, issues: '2',
  })
  expect(hostingInfo(result.current).deployments).toHaveLength(PAGE_SIZE)
})

it('allows a Sites-only role without making any sandbox or database request', async () => {
  http.mockImplementation(async () => Response.json({ enforced: true, permissions: ['sites.view', 'sites.read'] }))
  const { result } = show()
  await waitFor(() => expect(result.current.map.sites).toHaveLength(1))
  expect(http).toHaveBeenCalledTimes(1)
  for (const read of [context.agents, context.deployments, context.issues, context.configs, context.workspaces]) {
    expect(read).not.toHaveBeenCalled()
  }
  expect(result.current.access).toMatchObject({ sandboxes: false, publish: false, create: false, deploy: false })
  expect(hostingInfo({ ...result.current, map: { ...result.current.map, sites: [] } }).sites).toBe(true)
})

it('intersects page access, read and write grants with the session role', () => {
  const access = { enforced: true, permissions: ['sandboxes.view', 'sandboxes.read', 'sites.view', 'sites.read'] }
  expect(canViewPath(access, '/hosting')).toBe(true)
  expect(canViewPath({ ...access, permissions: ['sites.view'] }, '/hosting')).toBe(true)
  expect(canViewPath({ ...access, permissions: ['agents.view'] }, '/hosting')).toBe(true)
  expect(canViewPath({ ...access, permissions: ['storage.view'] }, '/hosting')).toBe(true)
  expect(canViewPath({ ...access, permissions: ['issues.view'] }, '/hosting')).toBe(false)
  const readonly = { create: false, publish: false, deploy: false }
  expect(hostingAccess(undefined, () => true)).toMatchObject(readonly)
  expect(hostingAccess(access, () => true)).toMatchObject(readonly)
  access.permissions.push('sandboxes.write', 'sites.write')
  expect(hostingAccess(access, () => false)).toMatchObject(readonly)
  expect(hostingAccess(access, () => true)).toMatchObject({ create: true, publish: true, deploy: true })
})

it('renders four finished apps around a read that never answers', async () => {
  const never = new Promise<void>(() => {})
  serve({ total: 5 }, (url) => url.endsWith('/2/app?limit=1') ? never : undefined)
  const { result } = show()
  await waitFor(() => expect(result.current.map.apps).toHaveLength(4))
  const { loading, appsPending, map, targets } = result.current
  expect(loading).toBe(false)
  expect(appsPending).toBe(true)
  expect(map.cards.map((card) => 'sandbox' in card ? card.sandbox.id : card.id)).toEqual(['0', '1', '2', '3', '4'])
  expect(map.cards[2]).toMatchObject({ pending: true })
  expect(map.apps.map(({ id }) => id)).toEqual(['0', '1', '3', '4'])
  expect(targets.map(({ id }) => id)).not.toContain('2')
  expect(map.databases).toHaveLength(1)
  expect(map.sites).toHaveLength(1)
})

it('reserves all named cards before the hosting capability comes back', async () => {
  const never = new Promise<void>(() => {})
  serve({ total: 2 }, (url) => url.endsWith('/app?capabilities=1') ? never : undefined)
  const { result } = show()
  await waitFor(() => expect(result.current.loading).toBe(false))
  expect(result.current.map.cards).toMatchObject([
    { sandbox: { id: '0' }, pending: true }, { sandbox: { id: '1' }, pending: true },
  ])
  expect(result.current.appsPending).toBe(true)
  expect(result.current.map.apps).toHaveLength(0)
})

it('shows apps and sites while databases load and connects them when ready', async () => {
  let release!: () => void
  const gate = new Promise<void>((resolve) => { release = resolve })
  const metrics = serve({}, (url) => url.endsWith('/app-services') ? gate : undefined)
  const { result } = show()
  await waitFor(() => expect(result.current.map.apps).toHaveLength(1))
  expect(result.current.loading).toBe(false)
  expect(result.current.appsPending).toBe(false)
  expect(result.current.databasesPending).toBe(true)
  expect(result.current.map.apps[0].databases).toHaveLength(0)
  expect(result.current.map.sites).toHaveLength(1)
  release()
  await waitFor(() => expect(result.current.databasesPending).toBe(false))
  expect(result.current.map.apps[0].databases[0].id).toBe('db')
  expect(metrics.ids).toEqual(['0'])
})

it('shows the database catalog before a slow site list, even with no sandboxes', async () => {
  context.sites.mockImplementationOnce(() => new Promise(() => {}))
  serve({ total: 0 })
  const { result } = show()
  await waitFor(() => expect(result.current.map.databases).toHaveLength(1))
  expect(result.current.loading).toBe(false)
  expect(result.current.databasesPending).toBe(false)
  expect(result.current.sitesPending).toBe(true)
})

it('pages agents with one lookahead row and buckets from their existing catalog', async () => {
  serve({ total: 0 })
  const rows = Array.from({ length: 10 }, (_, i) => ({
    id: String(i), name: 'Helper ' + i, bucket: 'files-' + i, enabled: true, systemPrompt: 'private',
  }))
  context.agents.mockImplementation(async ({ limit, offset }) => ({ agents: rows.slice(offset, offset + limit) }))
  context.configs.mockResolvedValue({ configs: rows })
  const { result } = show()
  await waitFor(() => expect(result.current.map.agents).toHaveLength(PAGE_SIZE))
  expect(result.current.agentPaging.next).toBe(true)
  expect(result.current.map.buckets).toHaveLength(PAGE_SIZE)
  expect(result.current.bucketPaging.next).toBe(true)
  expect(JSON.stringify(result.current.map)).not.toContain('private')
  act(() => {
    result.current.agentPaging.onPage(1)
    result.current.bucketPaging.onPage(1)
  })
  await waitFor(() => expect(result.current.map.agents).toHaveLength(2))
  expect(result.current.map.agents[0].name).toBe('Helper 8')
  expect(result.current.map.buckets[0].name).toBe('files-8')
  expect(result.current.agentPaging.next).toBe(false)
  expect(context.agents.mock.calls[1][0]).toMatchObject({ limit: 9, offset: 8 })
  expect(context.configs).toHaveBeenCalledOnce()
  expect(context.deployments).toHaveBeenCalledOnce()
  expect(context.deployments.mock.calls[0][0]).toMatchObject({ agentId: '', limit: 50 })
  expect(context.issues.mock.calls[0][0]).toMatchObject({ limit: 1, statusFilter: 1 })
})

it('preserves ordinary agent metadata and bounds untrusted names like other excerpts', async () => {
  serve({ total: 0 })
  const model = 'provider/customer-service-international-v2'
  const description = 'Help with password resets and session token errors'
  context.agents.mockResolvedValueOnce({ agents: [
    { id: 'one', name: 'Cookie assistant\nmore', model, description },
    { id: 'two', name: 'Unsafe\u202ename', model: 'hidden\u0000model' },
    { id: 'three', name: 'A'.repeat(180) },
  ] })
  const { result } = show()
  await waitFor(() => expect(result.current.map.agents).toHaveLength(3))
  expect(result.current.map.agents).toMatchObject([
    { name: 'Cookie assistant', model, description },
    { name: 'Agent', model: undefined },
    { name: 'A'.repeat(160) },
  ])
})

it('keeps an agent-only map independent of storage, workspace and issue grants', async () => {
  http.mockImplementation(async () => Response.json({ enforced: true, permissions: [
    'agents.view', 'agents.read', 'storage.view', 'issues.read', 'sandboxes.view',
  ] }))
  const { result } = show()
  await waitFor(() => expect(result.current.map.agents).toHaveLength(1))
  expect(result.current.map.buckets).toEqual([])
  expect(result.current.issues).toBeUndefined()
  expect(context.configs).not.toHaveBeenCalled()
  expect(context.issues).not.toHaveBeenCalled()
  expect(context.workspaces).not.toHaveBeenCalled()
  expect(http).toHaveBeenCalledOnce()
})

it('keeps the main map visible when agents and storage are slow', async () => {
  serve()
  context.agents.mockImplementationOnce(() => new Promise(() => {}))
  context.configs.mockImplementationOnce(() => new Promise(() => {}))
  const { result } = show()
  await waitFor(() => expect(result.current.map.apps).toHaveLength(1))
  expect(result.current).toMatchObject({ agentsPending: true, bucketsPending: true, loading: false })
  expect(context.deployments).not.toHaveBeenCalled()
})
