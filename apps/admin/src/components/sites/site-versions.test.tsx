// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { Site } from '@/server/sites'
import { SiteVersions } from './site-versions'

const rpc = vi.hoisted(() => ({
  listSiteVersions: vi.fn(),
  restoreSiteVersion: vi.fn(),
  deleteSiteVersion: vi.fn(),
  can: vi.fn(() => true),
}))
vi.mock('@/server/sites', () => rpc)
vi.mock('@/hooks/auth/use-permissions', () => ({
  usePermissions: () => ({ can: rpc.can }),
}))
afterEach(() => {
  cleanup()
  vi.resetAllMocks()
})
function show() {
  const site = {
    slug: 'demo',
    id: '1',
    status: 'active',
    currentVersion: 2,
    url: 'https://demo.example',
  } as Site
  const versions = [2, 1].map((version) => ({
    version,
    bytes: 123,
    files: 1,
    deleting: false,
  }))
  rpc.listSiteVersions.mockResolvedValue({ current: 2, versions, next: 0 })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SiteVersions site={site} />
    </QueryClientProvider>,
  )
  return { site, versions }
}
it('confirms the version being replaced and refreshes the live badge', async () => {
  const { site, versions } = show()
  fireEvent.click(await screen.findByText('Restore'))
  expect(rpc.restoreSiteVersion).not.toHaveBeenCalled()
  rpc.restoreSiteVersion.mockResolvedValue({ ...site, currentVersion: 1 })
  rpc.listSiteVersions.mockResolvedValue({ current: 1, versions, next: 0 })
  fireEvent.click(screen.getByText('Restore version'))
  await screen.findByText('Version 1 is live.')
  expect(rpc.restoreSiteVersion).toHaveBeenCalledWith('demo', 1, 2)
  await waitFor(() =>
    expect(screen.getByText('Live').closest('li')?.textContent).toContain(
      'Version 1',
    ),
  )
})
it('queues only an inactive version and removes actions while cleanup is pending', async () => {
  const { versions } = show()
  fireEvent.click(await screen.findByText('Delete'))
  expect(rpc.deleteSiteVersion).not.toHaveBeenCalled()
  rpc.deleteSiteVersion.mockResolvedValue(undefined)
  rpc.listSiteVersions.mockResolvedValue({
    current: 2,
    versions: [versions[0], { ...versions[1], deleting: true }],
    next: 0,
  })
  fireEvent.click(screen.getByText('Delete version'))
  await screen.findByText('Deletion pending')
  expect(rpc.deleteSiteVersion).toHaveBeenCalledWith('demo', 1)
  expect(screen.queryByText('Restore')).toBeNull()
})
it('keeps history visible to a read-only user', async () => {
  rpc.can.mockReturnValue(false)
  show()
  await screen.findByText('Version 1')
  expect(screen.queryByText('Delete')).toBeNull()
  expect(screen.queryByText('Restore')).toBeNull()
})
