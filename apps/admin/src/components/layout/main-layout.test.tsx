// @vitest-environment jsdom
import type { PropsWithChildren, ReactNode } from 'react'
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Outlet, RouterContextProvider, RouterProvider } from '@tanstack/react-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useProjectChange } from '@/components/hosting/use-projects'
import { PageAccess } from '@/components/auth/page-access'
import { myAccessKey } from '@/hooks/auth/use-my-access'
import { getActiveOrgId, setActiveOrgId } from '@/lib/active-org'
import { useDeploymentsAnswered, useDeploymentsNav, useDeploymentsSettled, useHostingRedesign } from '@/lib/hosting-redesign'
import { MainLayout } from './main-layout'
import { buildProducts } from './shell/products'

const scope = vi.hoisted(() => ({ gateway: '', org: '', user: '' }))
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/hooks/use-onboarding-sync', () => ({ useOnboardingSync: () => {} }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => scope.gateway }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: scope.org }], user: { id: scope.user } } } }),
}))
vi.mock('./shell/console-shell', () => ({
  ConsoleShell({ children }: PropsWithChildren) {
    const { products } = buildProducts({
      hostingRedesign: useHostingRedesign(), guardrails: false, customDomain: false,
      catalog: false, canManageBilling: false, badges: {},
    })
    return <><nav>{products.map((product) => <span key={product.id}>{product.label}</span>)}</nav>{children}</>
  },
}))

const request = vi.fn<typeof fetch>()
const client = new QueryClient()
const key = () => ['hosting-capabilities', scope.gateway, scope.org, scope.user]
const answer = (value: unknown) => Response.json({ enabled: true, hosting_redesign: value })
beforeEach(() => {
  Object.assign(scope, { gateway: 'https://one.example.test', org: 'first', user: 'member' })
  setActiveOrgId(scope.org)
  vi.stubGlobal('fetch', request)
  vi.stubGlobal('scrollTo', vi.fn())
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  client.clear()
  request.mockReset()
  vi.unstubAllGlobals()
  setActiveOrgId(null)
})

function visit(path: string, content: ReactNode = <div>Page content</div>) {
  const page = vi.fn(() => content)
  client.setQueryData([...myAccessKey, scope.gateway, getActiveOrgId()], { enforced: false, permissions: [] })
  const root = createRootRoute({ component: () => (
    <MainLayout>
      <PageAccess pathname={path}><Outlet /></PageAccess>
      <div>Notifications</div>
    </MainLayout>
  ) })
  const child = createRoute({ getParentRoute: () => root, path, component: page })
  const router = createRouter({
    routeTree: root.addChildren([child]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  render(<QueryClientProvider client={client}><RouterProvider router={router} /></QueryClientProvider>)
  return page
}

it.each([
  '/hosting', '/hosting/shop/production', '/hosting/apps/web',
  '/hosting/apps/web/releases/42', '/hosting/databases/db',
])('renders the original not-found page and never mounts %s when unlisted', async (path) => {
  request.mockResolvedValue(answer(false))
  const page = visit(path)
  await waitFor(() => expect(client.getQueryState(key())?.status).toBe('success'))
  expect(screen.getByText('Not Found')).toBeTruthy()
  expect(screen.getByText('Notifications')).toBeTruthy()
  expect(screen.getByText('Sandboxes')).toBeTruthy()
  expect(screen.queryByText('Hosting')).toBeNull()
  expect(page).not.toHaveBeenCalled()
  expect(request).toHaveBeenCalledTimes(1)
  expect(request).toHaveBeenCalledWith(scope.gateway + '/v1/hosting/capabilities',
    expect.objectContaining({ headers: { 'x-org-id': scope.org }, cache: 'no-store' }))
})

it('keeps the original console and ignores the project shortcut for an unlisted owner', async () => {
  request.mockResolvedValue(Response.json({
    enabled: true, hosting_redesign: false, can_write: true, can_place: true, can_change_production: true,
  }))
  const page = visit('/hosting')
  await waitFor(() => expect(client.getQueryState(key())?.status).toBe('success'))
  const event = new KeyboardEvent('keydown', { key: 'k', metaKey: true, cancelable: true })
  document.dispatchEvent(event)
  expect(event.defaultPrevented).toBe(false)
  expect(screen.getByText('Not Found')).toBeTruthy()
  expect(screen.getByText('Sandboxes')).toBeTruthy()
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(screen.queryByText('Hosting')).toBeNull()
  expect(page).not.toHaveBeenCalled()
  expect(request).toHaveBeenCalledOnce()
})

it.each([
  ['a gateway without the field', () => Response.json({ enabled: true })],
  ['an invalid flag', () => answer('true')],
  ['a missing endpoint', () => new Response(null, { status: 404 })],
  ['no read decision', () => Response.json({ hosting_redesign: false, enabled: false, can_write: false })],
  ['a server error', () => new Response(null, { status: 503 })],
  ['a failed request', () => Promise.reject(new Error('offline'))],
  ['an invalid response', () => new Response('not json')],
] as const)('keeps existing pages and navigation for %s', async (_, response) => {
  request.mockImplementation(async () => response())
  visit('/sites')
  await waitFor(() => expect(client.getQueryState(key())?.fetchStatus).toBe('idle'))
  expect(screen.getByText('Page content')).toBeTruthy()
  expect(screen.getByText('Sandboxes')).toBeTruthy()
  expect(screen.queryByText('Hosting')).toBeNull()
})

it('skips the capability request without an identity', async () => {
  scope.user = ''
  visit('/hosting')
  await screen.findByText('Not Found')
  expect(screen.queryByText('Hosting')).toBeNull()
  expect(request).not.toHaveBeenCalled()
})

it('waits for the organization header and renders the existing page while rollout is pending', async () => {
  setActiveOrgId('previous')
  let resolve!: (result: Response) => void
  request.mockReturnValueOnce(new Promise((finish) => { resolve = finish }))
  const page = visit('/sites')
  await screen.findByText('Checking your session')
  expect(page).not.toHaveBeenCalled()
  expect(request).not.toHaveBeenCalled()
  client.setQueryData([...myAccessKey, scope.gateway, scope.org], { enforced: false, permissions: [] })
  act(() => setActiveOrgId(scope.org))
  await screen.findByText('Page content')
  expect(screen.queryByText('Hosting')).toBeNull()
  expect(request).toHaveBeenCalledTimes(1)
  expect(client.getQueryState(key())?.status).toBe('pending')
  await act(async () => resolve(answer(true)))
  await screen.findByText('Hosting')
})

it('requires a fresh decision and supports projects being off independently of Hosting', async () => {
  client.setQueryData(key(), { redesign: true })
  let resolve!: (result: Response) => void
  request.mockReturnValueOnce(new Promise((finish) => { resolve = finish }))
  const page = visit('/hosting')
  await screen.findByText('Not Found')
  expect(screen.queryByText('Hosting')).toBeNull()
  expect(page).not.toHaveBeenCalled()
  resolve(Response.json({ hosting_redesign: true, enabled: false }))
  await screen.findByText('Hosting')
  expect(screen.getByText('Page content')).toBeTruthy()
})

it('fails closed on the first request even with a cached positive rollout from an earlier mount', async () => {
  client.setQueryData(key(), { redesign: true, enabled: true })
  request.mockRejectedValueOnce(new Error('offline'))
  const page = visit('/hosting')
  await waitFor(() => expect(client.getQueryState(key())?.status).toBe('error'))
  expect(screen.getByText('Not Found')).toBeTruthy()
  expect(page).not.toHaveBeenCalled()
})

it.each([
  ['an explicit false', () => answer(false)],
  ['a missing route', () => new Response(null, { status: 404 })],
] as const)('keeps the confirmed rollout through incomplete refreshes until %s', async (_, revoke) => {
  request.mockResolvedValueOnce(answer(true))
  visit('/hosting')
  const page = await screen.findByText('Page content')
  for (const response of [new Response(null, { status: 403 }), new Response(null, { status: 503 }),
    Response.json({ enabled: true }), answer('true'), new Response('not JSON')]) {
    request.mockResolvedValueOnce(response)
    await act(async () => { await client.invalidateQueries({ queryKey: key() }) })
    expect(screen.getByText('Page content')).toBe(page)
  }
  request.mockResolvedValueOnce(revoke())
  await act(async () => { await client.invalidateQueries({ queryKey: key() }) })
  await screen.findByText('Not Found')
  expect(screen.queryByText('Hosting')).toBeNull()
  expect(screen.queryByText('Page content')).toBeNull()
})

it('pauses polling during overlapping project writes and keeps the page mounted on a failed refetch', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  const pending: Array<{ signal: AbortSignal; finish: () => void }> = []
  function Write({ name }: { name: string }) {
    const { busy, run } = useProjectChange()
    return <button type="button" disabled={busy} onClick={() => void run((signal) =>
      new Promise<void>((finish) => { pending.push({ signal, finish }) }))}>{name}</button>
  }
  request.mockImplementation(async () => answer(true))
  visit('/hosting', <><Write name="Create sandbox" /><Write name="Create project" /></>)
  const sandbox = await screen.findByText('Create sandbox')
  fireEvent.click(sandbox)
  fireEvent.click(screen.getByText('Create project'))
  await act(async () => { await vi.advanceTimersByTimeAsync(30_001) })
  expect(request).toHaveBeenCalledTimes(1)
  request.mockRejectedValueOnce(new Error('offline'))
  await act(async () => { await client.invalidateQueries({ queryKey: key() }) })
  expect(request).toHaveBeenCalledTimes(2)
  expect(screen.getByText('Create sandbox')).toBe(sandbox)
  expect(pending.every(({ signal }) => !signal.aborted)).toBe(true)
  await act(async () => pending[0].finish())
  await act(async () => { await vi.advanceTimersByTimeAsync(30_001) })
  expect(request).toHaveBeenCalledTimes(2)
  await act(async () => pending[1].finish())
  await act(async () => { await vi.advanceTimersByTimeAsync(30_001) })
  expect(request).toHaveBeenCalledTimes(3)
  expect(screen.getByText('Create sandbox')).toBe(sandbox)
})

it('cancels late decisions and removes the old navigation on scope changes', async () => {
  let resolve!: (result: Response) => void
  request.mockReturnValueOnce(new Promise((finish) => { resolve = finish }))
  const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory({ initialEntries: ['/'] }) })
  const tree = () => (
    <RouterContextProvider router={router}>
      <QueryClientProvider client={client}><MainLayout>Existing page</MainLayout></QueryClientProvider>
    </RouterContextProvider>
  )
  const { rerender } = render(tree())
  await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
  const signal = request.mock.calls[0][1]?.signal
  scope.org = 'second'
  request.mockResolvedValueOnce(answer(false))
  act(() => setActiveOrgId(scope.org))
  await waitFor(() => expect(client.getQueryState(key())?.status).toBe('success'))
  expect(signal?.aborted).toBe(true)
  await act(async () => resolve(answer(true)))
  expect(screen.queryByText('Hosting')).toBeNull()
  request.mockResolvedValueOnce(answer(true))
  await act(async () => { await client.invalidateQueries({ queryKey: key() }) })
  await screen.findByText('Hosting')
  scope.gateway = 'https://two.example.test'
  client.setQueryData(key(), { redesign: true })
  request.mockResolvedValueOnce(answer(false))
  rerender(tree())
  expect(screen.queryByText('Hosting')).toBeNull()
  await waitFor(() => expect(client.getQueryState(key())?.fetchStatus).toBe('idle'))
  expect(screen.queryByText('Hosting')).toBeNull()
  scope.user = 'another'
  request.mockResolvedValueOnce(answer(false))
  rerender(tree())
  await waitFor(() => expect(client.getQueryState(key())?.status).toBe('success'))
  expect(screen.queryByText('Hosting')).toBeNull()
})

function Decision() {
  return <output>{`${useDeploymentsNav() ? 'on' : 'off'}, ${useDeploymentsSettled() ? 'settled' : 'waiting'}, ${useDeploymentsAnswered() ? 'answered' : 'no answer'}`}</output>
}
const nav = (value: boolean) => Response.json({ enabled: true, hosting_redesign: true, deployments_nav: value })
const again = () => act(async () => {
  await client.refetchQueries({ queryKey: key() })
  await new Promise((done) => setTimeout(done, 10))
})

it('a failed first read settles without an answer; the next good one answers', async () => {
  request.mockResolvedValueOnce(new Response(null, { status: 503 }))
  visit('/sites', <Decision />)
  await waitFor(() => expect(client.getQueryState(key())?.status).toBe('error'))
  expect(screen.getByRole('status').textContent).toBe('off, settled, no answer')
  request.mockResolvedValueOnce(nav(false))
  await again()
  expect(screen.getByRole('status').textContent).toBe('off, settled, answered')
})

it('a warm cache is not an answer, and a confirmed on outlives failed refreshes', async () => {
  client.setQueryData(key(), { redesign: true, feature: () => true })
  request.mockResolvedValueOnce(new Response(null, { status: 503 }))
  visit('/sites', <Decision />)
  await waitFor(() => expect(client.getQueryState(key())?.status).toBe('error'))
  expect(screen.getByRole('status').textContent).toBe('off, settled, no answer')
  request.mockResolvedValueOnce(nav(true))
  await again()
  expect(screen.getByRole('status').textContent).toBe('on, settled, answered')
  for (let i = 0; i < 2; i++) {
    request.mockRejectedValueOnce(new Error('offline'))
    await again()
    expect(screen.getByRole('status').textContent).toBe('on, settled, no answer')
  }
  request.mockResolvedValueOnce(nav(false))
  await again()
  expect(screen.getByRole('status').textContent).toBe('off, settled, answered')
})

it('a gateway without the capability route answers off', async () => {
  request.mockResolvedValueOnce(new Response(null, { status: 404 }))
  visit('/sites', <Decision />)
  await waitFor(() => expect(screen.getByRole('status').textContent).toBe('off, settled, answered'))
})
