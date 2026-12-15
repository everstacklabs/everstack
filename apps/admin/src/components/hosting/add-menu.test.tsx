// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { ComponentProps, ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { AddMenu } from './add-menu'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, params, search: _, children, ...props }: {
    to: string
    params?: { sandboxId: string }
    search?: unknown
    children: ReactNode
  }) => <a href={to.replace('$sandboxId', params?.sandboxId ?? '')} {...props}>{children}</a>,
}))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: () => true }) }))

const options: ComponentProps<typeof AddMenu> = {
  access: { create: true, deploy: true, publish: true, sandboxes: true, sites: true },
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

function show(overrides: Partial<typeof options> = {}) {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AddMenu {...options} {...overrides} />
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
  show({ catalog: { ...options.catalog!, ...catalog } })
  const menu = await openMenu()
  expect(menu.queryByText('New database')).toBeNull()
  expect(menu.getByText('New sandbox')).toBeTruthy()
})
