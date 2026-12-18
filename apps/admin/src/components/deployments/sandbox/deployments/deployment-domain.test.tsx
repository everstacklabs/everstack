// @vitest-environment jsdom
import { HostingRedesign } from '@/lib/hosting-redesign'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppStatus } from '@/server/sandbox-app'
import { DeploymentDomain } from './deployment-domain'
import { DeploymentsMenu } from './deployments-menu'

vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
const can = vi.fn((_permission: string) => true)
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can }) }))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  can.mockImplementation(() => true)
})

function serve(app: Partial<AppStatus>) {
  const sent: { method: string; body?: unknown }[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_url: string, init?: RequestInit) => {
      if (init?.method === 'POST' || init?.method === 'DELETE') sent.push({ method: init.method, body: init.body ? JSON.parse(String(init.body)) : undefined })
      return Response.json({ published: false, revision: 1, keep_running: false, ...app })
    }),
  )
  return sent
}

const wrap = (node: React.ReactNode, redesign = true) => render(
  <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
    <HostingRedesign value={redesign}>{node}</HostingRedesign>
  </QueryClientProvider>,
)

it('shows the two DNS records for the hostname and verifies it', async () => {
  const sent = serve({ published: true, url: 'https://app-1.apps.example.test', port: 3000 })
  const onDone = vi.fn()
  wrap(<DeploymentDomain sandboxId="sb1" onDone={onDone} />)
  const verify = (await screen.findByRole('button', { name: 'Verify DNS' })) as HTMLButtonElement
  expect(verify.disabled).toBe(true)
  fireEvent.change(screen.getByLabelText('Hostname'), { target: { value: ' Shop.Example.com ' } })
  expect(screen.getByText('shop.example.com')).toBeTruthy()
  expect(screen.getByText('app-1.apps.example.test')).toBeTruthy()
  expect(screen.getByText('_everstack.shop.example.com')).toBeTruthy()
  expect(screen.getByText('everstack=app-1')).toBeTruthy()
  fireEvent.click(verify)
  await waitFor(() => expect(onDone).toHaveBeenCalled())
  expect(sent).toEqual([{ method: 'POST', body: { domain: 'shop.example.com' } }])
})

it('disconnects a connected domain only after a confirmation', async () => {
  const sent = serve({ published: true, url: 'https://app-1.apps.example.test', port: 3000, domain: 'shop.example.com', domain_verified: false })
  const onDone = vi.fn()
  wrap(<DeploymentDomain sandboxId="sb1" onDone={onDone} />)
  expect((await screen.findByText('DNS verification expired')).closest('[data-status]')?.getAttribute('data-status')).toBe('error')
  fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }))
  expect(sent).toEqual([])
  await screen.findByText('Disconnect shop.example.com?')
  const confirm = screen.getAllByRole('button', { name: 'Disconnect' }).at(-1) as HTMLElement
  fireEvent.click(confirm)
  await waitFor(() => expect(onDone).toHaveBeenCalled())
  expect(sent).toEqual([{ method: 'POST', body: { domain: '' } }])
})

it('asks for a deployment before a domain', async () => {
  serve({ published: false })
  wrap(<DeploymentDomain sandboxId="sb1" onDone={() => {}} />)
  await screen.findByText('Deploy first, then add a domain')
  expect(screen.queryByRole('button', { name: 'Verify DNS' })).toBeNull()
})

it('unpublishes from the menu only after a confirmation', async () => {
  const sent = serve({ published: true, url: 'https://app-1.apps.example.test', port: 3000, active_release: 'r1' })
  // Radix opens a menu on a pointer event jsdom does not have.
  vi.stubGlobal('PointerEvent', MouseEvent)
  const onDomain = vi.fn()
  wrap(<DeploymentsMenu sandboxId="sb1" onDomain={onDomain} />)
  const menu = await screen.findByRole('button', { name: 'More deployment actions' })
  fireEvent.pointerDown(menu, { button: 0, ctrlKey: false })
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Custom domain' }))
  expect(onDomain).toHaveBeenCalled()
  fireEvent.pointerDown(screen.getByRole('button', { name: 'More deployment actions' }), { button: 0, ctrlKey: false })
  fireEvent.click(await screen.findByRole('menuitem', { name: 'Unpublish' }))
  await screen.findByText('Unpublish this application?')
  expect(sent).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: 'Unpublish' }))
  await waitFor(() => expect(sent).toEqual([{ method: 'DELETE', body: undefined }]))
})

it('offers Variables beside Custom domain for editors', async () => {
  serve({ published: true, port: 3000, active_release: 'r1' })
  vi.stubGlobal('PointerEvent', MouseEvent)
  const onVariables = vi.fn()
  wrap(<DeploymentsMenu sandboxId="sb1" onDomain={() => {}} onVariables={onVariables} />)
  fireEvent.pointerDown(await screen.findByRole('button', { name: 'More deployment actions' }), { button: 0, ctrlKey: false })
  await screen.findByRole('menuitem', { name: 'Custom domain' })
  fireEvent.click(screen.getByRole('menuitem', { name: 'Variables' }))
  expect(onVariables).toHaveBeenCalledOnce()
})

it('offers no menu to a role that can neither edit nor delete', async () => {
  can.mockImplementation(() => false)
  const fetched = serve({ published: true, url: 'https://app-1.apps.example.test', port: 3000, active_release: 'r1' })
  wrap(<DeploymentsMenu sandboxId="sb1" onDomain={() => {}} onVariables={() => {}} />)
  await waitFor(() => expect(vi.mocked(fetch)).toHaveBeenCalled())
  await new Promise((resolve) => setTimeout(resolve, 20))
  expect(screen.queryByRole('button', { name: 'More deployment actions' })).toBeNull()
  expect(fetched).toEqual([])
})

it('hides the domain action for a worker and asks before deactivation', async () => {
  const sent = serve({ published: true, worker: true, active_release: 'jobs' })
  vi.stubGlobal('PointerEvent', MouseEvent)
  wrap(<DeploymentsMenu sandboxId="sb1" onDomain={() => {}} onVariables={() => {}} />)
  fireEvent.pointerDown(await screen.findByRole('button', { name: 'More deployment actions' }), { button: 0, ctrlKey: false })
  await screen.findByRole('menuitem', { name: 'Variables' })
  expect(screen.queryByRole('menuitem', { name: 'Custom domain' })).toBeNull()
  fireEvent.click(screen.getByRole('menuitem', { name: 'Deactivate worker' }))
  await screen.findByText('Deactivate this worker?')
  expect(screen.queryByText(/public address/)).toBeNull()
  expect(sent).toEqual([])
  fireEvent.click(screen.getByRole('button', { name: 'Deactivate worker' }))
  await waitFor(() => expect(sent).toEqual([{ method: 'DELETE', body: undefined }]))
})

it('rejects opening the domain page for a private worker even if a stale URL is returned', async () => {
  const sent = serve({ published: true, worker: true, url: 'https://unused.example.test' })
  wrap(<DeploymentDomain sandboxId="sb1" onDone={() => {}} />)
  await screen.findByText('This worker is private')
  expect(screen.queryByRole('button', { name: 'Verify DNS' })).toBeNull()
  expect(sent).toEqual([])
})

it('keeps the DNS form when Hosting is off even if the application has a worker flag', async () => {
  serve({ published: true, worker: true, url: 'https://app-1.apps.example.test', port: 3000 })
  wrap(<DeploymentDomain sandboxId="sb1" onDone={() => {}} />, false)
  expect(await screen.findByRole('button', { name: 'Verify DNS' })).toBeTruthy()
  expect(screen.getByLabelText('Hostname')).toBeTruthy()
})

it('keeps Custom domain and Unpublish in the deployment menu when Hosting is off', async () => {
  serve({ published: true, worker: true, url: 'https://app-1.apps.example.test' })
  vi.stubGlobal('PointerEvent', MouseEvent)
  wrap(<DeploymentsMenu sandboxId="sb1" onDomain={() => {}} />, false)
  fireEvent.pointerDown(await screen.findByRole('button', { name: 'More deployment actions' }), { button: 0, ctrlKey: false })
  expect(await screen.findByRole('menuitem', { name: 'Custom domain' })).toBeTruthy()
  fireEvent.click(screen.getByRole('menuitem', { name: 'Unpublish' }))
  expect(await screen.findByText('Unpublish this application?')).toBeTruthy()
  expect(screen.queryByText(/Deactivate worker/)).toBeNull()
})
