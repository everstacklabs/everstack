// @vitest-environment jsdom
import { HostingRedesign } from '@/lib/hosting-redesign'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import type { AppDatabase, DatabaseCatalog } from '@/server/app-services'
import { DatabaseServices } from './database-services'

vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => '' }))
vi.mock('@tanstack/react-router', async (actual) => ({
  ...await actual<typeof import('@tanstack/react-router')>(),
  useLocation: () => window.location.hash.slice(1),
  Link: ({ children, params, to }: { children: string; params: { sandboxId: string }; to: string }) =>
    <a href={to.replace('$sandboxId', params.sandboxId)}>{children}</a>,
}))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

const base = '/v1/sandbox/app-services'
const service: AppDatabase = { id: 'first', kind: 'postgres', name: 'orders', linked_apps: [], status: 'ready' }
const button = (name: string) => screen.getByRole('button', { name }) as HTMLButtonElement

function open(options: Partial<DatabaseCatalog> = {}, redesign = true) {
  const catalog: DatabaseCatalog = { services: [], limit: 2, storage_gib: 5, can_provision: true, can_link: true, can_delete: true, ...options }
  const changes: unknown[] = []
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  vi.stubGlobal('fetch', vi.fn(async (url: string, init?: RequestInit) => {
    expect(init?.credentials).toBe('include')
    expect(init?.cache).toBe('no-store')
    if (init?.method === 'DELETE') {
      changes.push([url, init.method, JSON.parse(String(init.body))])
      catalog.services = catalog.services.map((db) => ({
        ...db, status: 'retained', purge_after: new Date(Date.now() + 6 * 86400_000).toISOString(),
      }))
      return new Response(null, { status: 204 })
    }
    if (init?.method === 'POST') {
      if (url.endsWith('/restore')) {
        changes.push([url, init.method, init.body])
        catalog.services = catalog.services.map(({ purge_after: _until, ...db }) => ({ ...db, status: 'ready' }))
        return new Response(null, { status: 204 })
      }
      const input = JSON.parse(String(init.body))
      changes.push([url, init.method, input])
      const db = { ...service, ...input, password: 'hidden-password', url: 'hidden-url' }
      catalog.services.push(db)
      return Response.json(db)
    }
    expect(url).toBe(base)
    return Response.json({ ...catalog, secret: 'hidden-secret' })
  }))
  render(<QueryClientProvider client={client}><HostingRedesign value={redesign}><DatabaseServices /></HostingRedesign></QueryClientProvider>)
  return { client, changes, catalog }
}

it('creates an independent database, confirms deletion by name and restores the retained data', async () => {
  const { changes, client } = open()
  fireEvent.click(await screen.findByRole('button', { name: 'New database' }))
  fireEvent.click(screen.getByRole('radio', { name: 'Redis' }))
  const name = screen.getByLabelText('Database name')
  for (const invalid of ['x', 'db-', 'NAME', 'my db', 'a'.repeat(49)]) {
    fireEvent.change(name, { target: { value: invalid } })
    expect(button('Create database').disabled).toBe(true)
  }
  fireEvent.change(name, { target: { value: 'sessions' } })
  fireEvent.click(button('Create database'))
  await screen.findByRole('button', { name: 'Delete sessions' })
  expect(screen.getByText('REDIS_URL')).toBeTruthy()
  expect(screen.getByText('5 GiB')).toBeTruthy()
  const retained = JSON.stringify([client.getQueriesData({}), client.getMutationCache().getAll().map((e) => e.state), document.body.innerHTML])
  expect(retained).not.toContain('hidden-')
  fireEvent.click(button('Delete sessions'))
  expect(button('Delete database').disabled).toBe(true)
  fireEvent.change(screen.getByLabelText('Type sessions to confirm'), { target: { value: 'orders' } })
  expect(button('Delete database').disabled).toBe(true)
  fireEvent.change(screen.getByLabelText('Type sessions to confirm'), { target: { value: 'sessions' } })
  fireEvent.click(button('Delete database'))
  await screen.findByText('Awaiting deletion')
  expect(document.querySelector('time')?.dateTime).toBeTruthy()
  fireEvent.click(button('Restore sessions'))
  await screen.findByText('Ready')
  expect(button('Delete sessions')).toBeTruthy()
  expect(screen.getByText('REDIS_URL')).toBeTruthy()
  expect(changes).toEqual([
    [base, 'POST', { kind: 'redis', name: 'sessions' }],
    [base + '/first', 'DELETE', { confirm_name: 'sessions' }],
    [base + '/first/restore', 'POST', undefined],
  ])
})

it('links back to saved or live apps and prevents deletion until the links are gone', async () => {
  const { catalog, client } = open({ services: [{ ...service, linked_apps: ['sandbox-1', 'sandbox-2'] }] })
  const link = await screen.findByRole('link', { name: 'sandbox-1' })
  expect(link.getAttribute('href')).toBe('/deployments/sandboxes/sandbox-1/deployments/variables')
  expect(screen.queryByRole('button', { name: 'Delete orders' })).toBeNull()
  fireEvent.click(button('New database'))
  fireEvent.change(screen.getByLabelText('Database name'), { target: { value: 'orders' } })
  expect(button('Create database').disabled).toBe(true)
  expect(screen.getByRole('alert').textContent).toContain('already in use')
  catalog.services = [service]
  await client.invalidateQueries()
  await waitFor(() => expect(button('Delete orders')).toBeTruthy())
})

it('respects a read-only catalog and hides restore after the retention deadline', async () => {
  const { catalog, client } = open({ services: [{ ...service, linked_apps: ['app'] }], can_link: false, can_delete: false, can_provision: false })
  await screen.findByText('orders')
  expect(screen.queryByRole('link')).toBeNull()
  expect(screen.queryByRole('button')).toBeNull()
  catalog.can_provision = true
  catalog.limit = 1
  catalog.services = [{ ...service, status: 'retained', purge_after: new Date(0).toISOString() }]
  await client.invalidateQueries()
  await screen.findByText(/restore window has ended/)
  expect(screen.queryByRole('button')).toBeNull()
  expect(screen.getByText(/All database slots/)).toBeTruthy()
})

it('keeps restore available when new regional storage is full or temporarily unavailable', async () => {
  const { catalog, client } = open({
    pool_status: 'full',
    services: [{ ...service, status: 'retained', purge_after: new Date(Date.now() + 86400_000).toISOString() }],
  })
  await screen.findByText(/region has no free database slots/)
  expect(screen.queryByRole('button', { name: 'New database' })).toBeNull()
  expect(button('Restore orders')).toBeTruthy()
  catalog.pool_status = 'unavailable'
  await client.invalidateQueries()
  await screen.findByText(/couldn’t check database capacity/)
  fireEvent.click(button('Restore orders'))
  await screen.findByText('Ready')
  expect(screen.queryByRole('button', { name: 'New database' })).toBeNull()
  delete catalog.pool_status
  await client.invalidateQueries()
  await screen.findByRole('button', { name: 'New database' })
})

it('reports regional exhaustion when another instance takes the last disk during creation', async () => {
  const { catalog } = open()
  fireEvent.click(await screen.findByRole('button', { name: 'New database' }))
  fireEvent.change(screen.getByLabelText('Database name'), { target: { value: 'orders' } })
  vi.mocked(fetch).mockResolvedValueOnce(new Response(null, { status: 507 }))
  fireEvent.click(button('Create database'))
  await screen.findByText(/region has no free database slots/)
  expect(catalog.services).toHaveLength(0)
  expect(screen.queryByText(/awaiting deletion/)).toBeNull()
})

it('scrolls to the database selected on the map after the catalog arrives', async () => {
  const previous = HTMLElement.prototype.scrollIntoView
  const scroll = vi.fn()
  HTMLElement.prototype.scrollIntoView = scroll
  window.location.hash = '#database-second'
  try {
    open({ services: [service, { ...service, id: 'second', name: 'inventory' }] })
    await waitFor(() => expect(scroll).toHaveBeenCalledTimes(1))
    expect(scroll.mock.contexts[0]).toBe(document.getElementById('database-second'))
    expect(document.getElementById('database-second')?.getAttribute('aria-current')).toBe('location')
    expect(document.getElementById('database-first')?.hasAttribute('aria-current')).toBe(false)
  } finally {
    window.location.hash = ''
    HTMLElement.prototype.scrollIntoView = previous
  }
})

it('keeps the original database list and icons without map selection or inspector actions when Hosting is off', async () => {
  window.location.hash = '#database-first'
  try {
    open({ services: [service, { ...service, id: 'second', name: 'cache', kind: 'redis' }], limit: 3, can_connect: true }, false)
    expect((await screen.findByText('Postgres')).querySelector('svg')).toBeTruthy()
    expect(screen.getByText('Redis').querySelector('svg')).toBeTruthy()
    expect(document.getElementById('database-first')).toBeNull()
    expect(screen.getByRole('button', { name: 'New database' })).toBeTruthy()
    expect(screen.queryByText(/Test connection|Inspector/)).toBeNull()
  } finally {
    window.location.hash = ''
  }
})
