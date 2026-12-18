// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { AskPalette } from './ask-palette'
import type { HostingInfo } from './hosting-scope'
import { buildProducts } from './products'

const state = vi.hoisted(() => ({ info: undefined as HostingInfo | undefined, navigate: vi.fn() }))
vi.mock('@tanstack/react-router', async (actual) => ({
  ...await actual<typeof import('@tanstack/react-router')>(), useNavigate: () => state.navigate,
}))
vi.mock('./hosting-scope', () => ({ useHostingInfo: () => state.info }))
vi.mock('@/hooks/auth/use-auth', () => ({ useSession: () => ({}) }))
vi.mock('@/hooks/auth/use-my-access', () => ({ useMyAccess: () => ({}) }))
vi.mock('@/hooks/deployments/use-agents', () => ({ useAgents: () => ({}) }))

const flags = { guardrails: false, customDomain: false, catalog: false, canManageBilling: false, badges: {} }
const app = { id: 'web', name: 'Storefront' }
const results: HostingInfo = {
  name: 'Retail', databases: true, stores: [{ id: 'db', name: 'orders' }], sites: false,
  deployments: [], variables: [], jobs: [], domains: [],
}

beforeEach(() => {
  state.info = results
  state.navigate.mockClear()
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  Element.prototype.scrollIntoView = vi.fn()
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(Element.prototype, 'scrollIntoView')
})

function openPalette(findHosting = false, hostingRedesign = true) {
  const config = buildProducts({ ...flags, hostingRedesign })
  const client = new QueryClient()
  const tree = () => (
    <QueryClientProvider client={client}>
      <AskPalette {...config} open findHosting={findHosting} onOpenChange={vi.fn()} />
    </QueryClientProvider>
  )
  const { rerender } = render(tree())
  return { input: screen.getByRole('combobox'), refresh: () => rerender(tree()) }
}

it('selects the exact app when its probe finishes after the database list and search input', async () => {
  const { input, refresh } = openPalette()
  fireEvent.change(input, { target: { value: 'Storefront' } })
  await waitFor(() => expect(screen.queryByText('orders')).toBeNull())
  state.info = { ...results, deployments: [app], variables: [app] }
  refresh()
  const row = await screen.findByText('App')
  await waitFor(() => expect(row.closest('[role=option]')?.getAttribute('aria-selected')).toBe('true'))
  expect(screen.queryByText('orders')).toBeNull()
  expect(row.closest('[role=option]')?.getAttribute('data-value')).not.toContain(app.name)
  fireEvent.keyDown(input, { key: 'Enter' })
  expect(state.navigate).toHaveBeenCalledWith(expect.objectContaining({ to: '/hosting/apps/$sandboxId', params: { sandboxId: 'web' } }))
})

it('keeps a database matched when incoming app results move it down the list', async () => {
  const { input, refresh } = openPalette(true)
  fireEvent.change(input, { target: { value: 'orders' } })
  await screen.findByText('Database')
  state.info = { ...results, deployments: [app] }
  refresh()
  await waitFor(() => expect(screen.queryByText('Storefront')).toBeNull())
  fireEvent.keyDown(input, { key: 'Enter' })
  expect(state.navigate).toHaveBeenCalledWith({ to: '/hosting/databases/$databaseId', params: { databaseId: 'db' } })
})

it('respects a keyboard choice when another matching app arrives', async () => {
  const east = { id: 'east', name: 'Storefront East' }
  const west = { id: 'west', name: 'Storefront West' }
  state.info = { ...results, deployments: [east, west] }
  const { input, refresh } = openPalette(true)
  fireEvent.change(input, { target: { value: 'Storefront' } })
  const chosen = screen.getByRole('option', { name: 'Storefront West Deployments' })
  fireEvent.keyDown(input, { key: 'End' })
  await waitFor(() => expect(chosen?.getAttribute('aria-selected')).toBe('true'))
  state.info = { ...results, deployments: [app, east, west] }
  refresh()
  expect(chosen?.getAttribute('aria-selected')).toBe('true')
  fireEvent.keyDown(input, { key: 'Enter' })
  expect(state.navigate).toHaveBeenCalledWith(expect.objectContaining({ params: { sandboxId: 'west' }, hash: 'releases' }))
})

it('keeps ordinary page searches working after a Hosting match', async () => {
  state.info = { ...results, deployments: [app] }
  const { input } = openPalette()
  fireEvent.change(input, { target: { value: 'Storefront' } })
  await screen.findByText('App')
  fireEvent.change(input, { target: { value: 'Observability Logs' } })
  const row = await screen.findByText('Logs')
  await waitFor(() => expect(row.closest('[role=option]')?.getAttribute('aria-selected')).toBe('true'))
  fireEvent.keyDown(input, { key: 'Enter' })
  expect(state.navigate).toHaveBeenCalledWith({ to: '/observability/logs' })
})

it('keeps the original page palette and ignores stale Hosting selections when the rollout is off', async () => {
  state.info = { ...results, deployments: [app] }
  const { input } = openPalette(true, false)
  expect(input.getAttribute('placeholder')).toBe('Ask the assistant, or go to a page or agent…')
  fireEvent.change(input, { target: { value: 'Storefront' } })
  expect(screen.queryByText('App')).toBeNull()
  expect(document.querySelector('[data-value^="hosting-"]')).toBeNull()
  fireEvent.change(input, { target: { value: 'Observability Logs' } })
  const row = await screen.findByText('Logs')
  await waitFor(() => expect(row.closest('[role=option]')?.getAttribute('aria-selected')).toBe('true'))
  fireEvent.keyDown(input, { key: 'Enter' })
  expect(state.navigate).toHaveBeenCalledWith({ to: '/observability/logs' })
})
