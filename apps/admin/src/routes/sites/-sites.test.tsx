// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { Route } from './index'
import { Route as Detail } from './$slug'

const api = vi.hoisted(() => ({
  getHostingCapabilities: vi.fn(),
  listAllSites: vi.fn(),
  getSite: vi.fn(),
  listSiteVersions: vi.fn(),
  navigate: vi.fn(),
}))
vi.mock('@/server/sites', () => api)
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/hooks/auth/use-permissions', () => ({
  usePermissions: () => ({ can: () => true }),
}))
vi.mock('@/hooks/auth', () => ({ useSignOut: vi.fn() }))
vi.mock('@/lib/page-memory', () => ({ restorePageMemory: vi.fn(), useRememberPage: vi.fn() }))
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  useNavigate: () => api.navigate,
}))

let client: QueryClient
beforeAll(async () => {
  await Promise.all([Route.options.component?.preload?.(), Detail.options.component?.preload?.()])
}, 30_000)
beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class {
    observe() {}
    unobserve() {}
    disconnect() {}
  })
  client = new QueryClient()
  vi.spyOn(Route, 'useSearch').mockReturnValue({})
  vi.spyOn(Route, 'useNavigate').mockReturnValue(vi.fn())
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  api.listAllSites.mockReset()
  api.getSite.mockReset()
  api.listSiteVersions.mockReset()
  api.getHostingCapabilities.mockReset()
  api.navigate.mockReset()
})

function openSites() {
  const Page = Route.options.component!
  render(<QueryClientProvider client={client}><Page /></QueryClientProvider>)
}

function openDetail(tab: 'overview' | 'versions' | 'settings') {
  vi.spyOn(Detail, 'useSearch').mockReturnValue({ tab })
  vi.spyOn(Detail, 'useParams').mockReturnValue({ slug: 'docs' })
  vi.spyOn(Detail, 'useNavigate').mockReturnValue(api.navigate)
  const Page = Detail.options.component!
  return render(<QueryClientProvider client={client}><Page /></QueryClientProvider>)
}

const detail = {
  id: 'my-docs', slug: 'docs', url: 'https://docs.sites.example', status: 'active',
  currentVersion: 3, spaFallback: true, access: 'noindex', fileCount: 17, totalBytes: 2048,
}

it('leaves loading as soon as the gateway reports hosting is off, without listing or offering publish', async () => {
  api.getHostingCapabilities.mockResolvedValue({ hostingEnabled: false })
  api.listAllSites.mockRejectedValue(new Error('Hosting unavailable'))
  openSites()
  expect(await screen.findByText(/hosting is not enabled/i, {}, { timeout: 500 })).toBeTruthy()
  expect(api.listAllSites).not.toHaveBeenCalled()
  expect(screen.queryByLabelText('Loading sites')).toBeNull()
  expect(screen.queryAllByRole('button', { name: 'Publish site' })).toHaveLength(0)
})

it('only offers publishing once hosting is available', async () => {
  api.getHostingCapabilities.mockResolvedValue({ hostingEnabled: true, baseDomain: 'sites.example' })
  api.listAllSites.mockResolvedValue([])
  openSites()
  expect(screen.queryAllByRole('button', { name: 'Publish site' })).toHaveLength(0)
  expect(await screen.findByText('No sites yet')).toBeTruthy()
  expect(screen.getAllByRole('button', { name: 'Publish site' }).length).toBeGreaterThan(0)
})

it('replaces the loading rows with real sites and opens the selected site', async () => {
  api.getHostingCapabilities.mockResolvedValue({ hostingEnabled: true, baseDomain: 'sites.example' })
  api.listAllSites.mockResolvedValue([detail])
  openSites()
  expect(screen.getByLabelText('Loading sites')).toBeTruthy()
  const site = await screen.findByText('docs.sites.example')
  expect(screen.queryByLabelText('Loading sites')).toBeNull()
  expect(screen.getByText('v3')).toBeTruthy()
  expect(screen.getByText('SPA fallback')).toBeTruthy()
  fireEvent.click(site)
  expect(api.navigate).toHaveBeenCalledWith({ to: '/sites/$slug', params: { slug: 'docs' } })
})

it('exposes a list failure promptly and allows retry instead of holding the skeleton', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  api.getHostingCapabilities.mockResolvedValue({ hostingEnabled: true })
  api.listAllSites.mockRejectedValueOnce(new Error('Unavailable')).mockResolvedValueOnce([])
  openSites()
  fireEvent.click(await screen.findByRole('button', { name: 'Try again' }, { timeout: 500 }))
  expect(await screen.findByText('No sites yet')).toBeTruthy()
  expect(api.listAllSites).toHaveBeenCalledTimes(2)
})

it('distinguishes a failed availability check from a disabled installation and retries it', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  api.getHostingCapabilities.mockRejectedValueOnce(new Error('Timed out')).mockResolvedValueOnce({ hostingEnabled: true })
  api.listAllSites.mockResolvedValue([])
  openSites()
  expect((await screen.findByRole('alert')).textContent).toContain("Couldn't check site hosting")
  expect(api.listAllSites).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('No sites yet')).toBeTruthy()
  expect(api.getHostingCapabilities).toHaveBeenCalledTimes(2)
})

it('keeps site navigation and overview labels while loading, then lets a failed read recover', async () => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
  api.getSite.mockRejectedValueOnce(new Error('Gateway unavailable')).mockResolvedValueOnce(detail)
  openDetail('overview')
  expect(screen.getByRole('tab', { name: 'Overview', selected: true })).toBeTruthy()
  expect(screen.getByRole('status', { name: 'Loading site' }).textContent).toContain('Live version')
  expect(screen.queryByRole('button', { name: 'Open site' })).toBeNull()
  fireEvent.click(await screen.findByRole('button', { name: 'Try again' }))
  expect(await screen.findByRole('heading', { name: 'docs' })).toBeTruthy()
  expect(screen.queryByLabelText('Loading site')).toBeNull()
  expect(api.getSite).toHaveBeenCalledTimes(2)
})

it('keeps the history layout through both reads and aborts pagination on exit', async () => {
  api.getSite.mockResolvedValue(detail)
  api.listSiteVersions.mockReturnValue(new Promise(() => {}))
  const { unmount } = openDetail('versions')
  expect(screen.getByRole('status', { name: 'Loading deployments' })).toBeTruthy()
  expect(screen.getByRole('tab', { name: 'Deployments', selected: true })).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Refresh' }).hasAttribute('disabled')).toBe(true)
  await waitFor(() => expect(api.listSiteVersions).toHaveBeenCalledTimes(1))
  expect(screen.getByRole('status', { name: 'Loading deployments' })).toBeTruthy()
  const [slug, cursor, signal] = api.listSiteVersions.mock.calls[0]!
  expect([slug, cursor, signal.aborted]).toEqual(['docs', 0, false])
  unmount()
  expect(signal.aborted).toBe(true)
})

it('shows the settings frame without actionable controls until the site is available', async () => {
  api.getSite.mockResolvedValue(detail)
  openDetail('settings')
  expect(screen.getByRole('status', { name: 'Loading site' }).textContent).toContain('Serving')
  expect(screen.queryByRole('switch')).toBeNull()
  expect(await screen.findByRole('switch')).toBeTruthy()
  expect(screen.queryByLabelText('Loading site')).toBeNull()
})
