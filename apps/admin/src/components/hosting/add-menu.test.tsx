// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { AddMenu, EmptyHosting } from './add-menu'
import { useHostingActions } from './use-hosting-actions'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, params, search: _, children, ...props }: {
    to: string
    params?: { sandboxId: string }
    search?: unknown
    children: ReactNode
  }) => <a href={to.replace('$sandboxId', params?.sandboxId ?? '')} {...props}>{children}</a>,
}))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: () => true }) }))

const options: Parameters<typeof useHostingActions>[0] = {
  access: { create: true, deploy: true, remove: true, publish: true, sandboxes: true, sites: true, agents: true, storage: true, workspace: true, issues: true },
  targets: [{
    id: 'web', name: 'Website', tenantId: 'org', sessionId: '', status: 'running',
    backend: 'docker', createdAt: '', expiresAt: '', containerId: '', image: '',
  }],
  catalog: { can_provision: true, can_link: true, can_delete: true, limit: 4, services: [], storage_gib: 1 },
  sites: { hostingEnabled: true, anonymousPublishingEnabled: false, baseDomain: 'sites.test' },
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function Actions({ options, empty }: { options: Parameters<typeof useHostingActions>[0]; empty: boolean }) {
  const actions = useHostingActions(options)
  return <><AddMenu actions={actions} />{empty && <EmptyHosting actions={actions} />}{actions.dialog}</>
}

function show(overrides: Partial<typeof options> = {}, empty = false) {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Actions options={{ ...options, ...overrides }} empty={empty} />
    </QueryClientProvider>,
  )
}

async function openMenu() {
  fireEvent.keyDown(screen.getByRole('button', { name: 'Add' }), { key: 'Enter' })
  return within(await screen.findByRole('menu'))
}

it('opens a keyboard menu with real destinations and the current deployment choices', async () => {
  show()
  const menu = await openMenu()
  expect(menu.getAllByRole('menuitem')).toHaveLength(4)
  expect(menu.getByText('New sandbox').getAttribute('href')).toBe('/deployments/sandboxes/new')
  fireEvent.click(menu.getByText('New deployment'))
  const dialog = within(await screen.findByRole('dialog', { name: 'New deployment' }))
  expect(dialog.getByRole('link', { name: 'Website' }).getAttribute('href')).toBe('/deployments/sandboxes/web/deployments/new')
})

it.each([
  ['New database', 'New database'],
  ['Publish site', 'Publish a static site'],
])('opens the existing %s flow', async (action, title) => {
  show()
  const menu = await openMenu()
  fireEvent.click(menu.getByText(action))
  expect(await screen.findByRole('dialog', { name: title })).toBeTruthy()
})

it('hides Add for a read-only role regardless of capacity', () => {
  show({ access: { ...options.access, create: false, deploy: false, publish: false } })
  expect(screen.queryByRole('button')).toBeNull()
})

it('leaves out disabled flows, including deployments without a target', async () => {
  show({ targets: [], catalog: undefined, sites: undefined })
  const menu = await openMenu()
  expect(menu.getAllByRole('menuitem').map((el) => el.textContent)).toEqual(['New sandbox'])
})

it.each([
  { limit: 0 }, { can_provision: false }, { pool_status: 'full' as const }, { pool_status: 'unavailable' as const },
])('hides database creation when the catalog reports %j', async (catalog) => {
  show({ targets: [], catalog: { ...options.catalog!, ...catalog } }, true)
  expect(screen.queryByText('New database')).toBeNull()
  const menu = await openMenu()
  expect(menu.queryByText('New database')).toBeNull()
  expect(menu.getByText('New sandbox')).toBeTruthy()
})

it('starts with deployment setup on an empty instance and shares the sandbox link with Add', async () => {
  show({ targets: [] }, true)
  const start = screen.getByRole('link', { name: /Deploy an app/ })
  const empty = within(start.closest('[data-slot="list-empty"]') as HTMLElement)
  expect(empty.getAllByRole('button')).toEqual([
    empty.getByRole('button', { name: /New database/ }), empty.getByRole('button', { name: /Publish site/ }),
  ])
  expect(empty.getByText(/Create a private Postgres/)).toBeTruthy()
  expect(empty.getByText(/Upload a folder/)).toBeTruthy()
  const menu = await openMenu()
  expect(menu.getByText('New sandbox').getAttribute('href')).toBe(start.getAttribute('href'))
  expect(menu.queryByText('New deployment')).toBeNull()
})

it.each([
  ['New database', 'New database'],
  ['Publish site', 'Publish a static site'],
])('opens %s directly from the empty page and restores focus on close', async (action, title) => {
  show({ targets: [] }, true)
  const trigger = screen.getByRole('button', { name: new RegExp(action) })
  fireEvent.click(trigger)
  const dialog = await screen.findByRole('dialog', { name: title })
  fireEvent.keyDown(dialog, { key: 'Escape' })
  await vi.waitFor(() => expect(document.activeElement).toBe(trigger))
})

it('only offers deployment setup to a member without database or publishing rights', async () => {
  show({
    targets: [], access: { ...options.access, publish: false },
    catalog: { ...options.catalog!, can_provision: false },
  }, true)
  expect(screen.getByRole('link', { name: /Deploy an app/ })).toBeTruthy()
  expect(screen.getAllByRole('button')).toHaveLength(1)
  const menu = await openMenu()
  expect(menu.getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['New sandbox'])
})

it('can offer just site publishing in both places', async () => {
  show({ targets: [], access: { ...options.access, create: false, deploy: false } }, true)
  expect(screen.queryByRole('link')).toBeNull()
  expect(screen.getByRole('button', { name: /Publish site/ })).toBeTruthy()
  expect(screen.queryByText('New database')).toBeNull()
  const menu = await openMenu()
  expect(menu.getAllByRole('menuitem').map((item) => item.textContent)).toEqual(['Publish site'])
})
