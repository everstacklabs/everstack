// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { HostingOverview } from './hosting-overview'

const read = vi.hoisted(() => vi.fn())
vi.mock('./use-hosting-map', () => ({ useHostingMap: read, PAGE_SIZE: 8 }))
vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, children }: { to: string; children: ReactNode }) => <a href={to}>{children}</a>,
}))

const access = { sandboxes: true, sites: true, create: true, deploy: true, publish: true }
const empty = { agents: [], buckets: [], cards: [], apps: [], databases: [], sites: [], sandboxes: [] }
const sandbox = { id: 'one', name: 'Invoicing', status: 'stopped' }

function show(overrides: object, page = 0) {
  const onPage = vi.fn()
  const retryFailed = vi.fn()
  read.mockReturnValue({
    access, appTools: new Map([[sandbox.id, { appServices: true }]]), scope: { editApp: () => true, editDatabase: () => true }, map: empty, targets: [], problems: [], total: 0, running: 0,
    instanceName: 'Inventory', retryFailed, ...overrides,
  })
  render(<HostingOverview page={page} onPage={onPage} />)
  return { onPage, retryFailed }
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

it('shows content-shaped placeholders and no invented counts while loading', () => {
  show({ loading: true })
  const loading = screen.getByRole('status', { name: 'Loading hosting overview' })
  expect(loading.querySelectorAll('.hosting-card')).toHaveLength(8)
  expect(screen.queryByLabelText('Hosting summary')).toBeNull()
  expect(screen.queryByText('Nothing hosted yet')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
})

it('directs an empty instance to the first available flow', () => {
  show({})
  const start = screen.getByRole('link', { name: /Deploy an app/ })
  expect(start.getAttribute('href')).toBe('/deployments/sandboxes/new')
  expect(start.textContent).toContain('Start a sandbox')
  expect(screen.queryByText('New database')).toBeNull()
  expect(screen.getByRole('button', { name: 'Add' })).toBeTruthy()
})

it('does not offer creation or misleading instructions to a reader', () => {
  show({ access: { ...access, create: false, deploy: false, publish: false } })
  expect(screen.getByText('Read only')).toBeTruthy()
  expect(screen.getByText('An instance admin can add the first app or site.')).toBeTruthy()
  expect(screen.queryByRole('link')).toBeNull()
  expect(screen.queryByText('New database')).toBeNull()
  expect(screen.queryByText('Publish site')).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
})

it('distinguishes access denied from an empty account', () => {
  show({ access: {} })
  expect(screen.getByText('No hosting access')).toBeTruthy()
  expect(screen.queryByText('Nothing hosted yet')).toBeNull()
})

it('keeps the sandbox when hosting is off and omits unavailable figures', () => {
  show({
    appsOff: true, sitesOff: true, total: 1,
    map: { ...empty, sandboxes: [{ sandbox }] },
  })
  expect(screen.getByText('App and site hosting are off for this instance.')).toBeTruthy()
  expect(screen.getByRole('link', { name: /Invoicing/ })).toBeTruthy()
  const strip = screen.getByLabelText('Hosting summary')
  expect(Array.from(strip.querySelectorAll('dt'), (label) => label.textContent)).toEqual(['Sandboxes'])
  expect(within(strip).getByText('1')).toBeTruthy()
  expect(within(strip).getByText('0 running')).toBeTruthy()
  expect(screen.getByRole('heading', { name: 'Inventory' })).toBeTruthy()
})

it('keeps available cards during partial failures, flags real problems and retries', () => {
  const failed = { sandbox, failed: true }
  const orders = { id: 'two', name: 'Orders', databases: [], status: 'Unhealthy', attention: 'Health check failed' }
  const { retryFailed, onPage } = show({
    appsEnabled: true, problems: ['sites'], total: 50,
    map: { ...empty, cards: [failed, orders], sandboxes: [failed], apps: [orders] },
  })
  const alert = within(screen.getByRole('alert'))
  expect(alert.getByText(/Couldn’t load sites/)).toBeTruthy()
  expect(alert.getByText(/app status for Invoicing/)).toBeTruthy()
  expect(within(screen.getByLabelText('Hosting map')).getByText('Orders')).toBeTruthy()
  expect(within(screen.getByRole('region', { name: 'Needs attention' })).getByText('Orders')).toBeTruthy()
  const summary = within(screen.getByLabelText('Hosting summary'))
  expect(summary.getByText('Apps shown')).toBeTruthy()
  expect(summary.getByText('50')).toBeTruthy()
  expect(summary.queryByText('Sites')).toBeNull()
  fireEvent.click(alert.getByRole('button', { name: 'Try again' }))
  expect(retryFailed).toHaveBeenCalledOnce()
  fireEvent.click(screen.getByRole('button', { name: 'Next page' }))
  expect(onPage).toHaveBeenCalledWith(1)
})

it('offers a retry when every read fails without exposing transport details', () => {
  const log = vi.spyOn(console, 'error').mockImplementation(() => {})
  const { retryFailed } = show({ problems: ['sandboxes'], error: new Error('private response') })
  expect(screen.getByRole('alert').textContent).toContain('Couldn’t load hosting')
  expect(document.body.textContent).not.toContain('private response')
  expect(JSON.stringify(log.mock.calls)).not.toContain('private response')
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(retryFailed).toHaveBeenCalledOnce()
})

it('moves to the last remaining page after deletion', () => {
  const { onPage } = show({ total: 8 }, 1)
  expect(onPage).toHaveBeenCalledWith(0)
})

it('keeps the slot, hides incomplete totals and surfaces known problems during slow reads', () => {
  const waiting = { sandbox, pending: true }
  const failed = { sandbox: { ...sandbox, id: 'three', name: 'Dispatch' }, failed: true }
  const orders = { id: 'two', name: 'Orders', databases: [], status: 'Unhealthy', attention: 'Health check failed' }
  const { retryFailed } = show({
    appsEnabled: true, appsPending: true, databasesPending: true, sitesPending: true,
    total: 3, refreshing: true, sites: { hostingEnabled: true }, access: { ...access, publish: false },
    map: { ...empty, cards: [waiting, orders, failed], sandboxes: [waiting, failed], apps: [orders] },
  })
  const map = screen.getByLabelText('Hosting map')
  expect(map.querySelector('[data-apps]')).toBeTruthy()
  expect(map.querySelector('[data-resources]')).toBeTruthy()
  const slot = within(map).getByRole('status', { name: 'Loading app for Invoicing' })
  expect(slot.textContent).toContain('Invoicing')
  expect(slot.hasAttribute('aria-label')).toBe(false)
  expect(slot.getAttribute('aria-labelledby')).not.toContain('Invoicing')
  expect(slot.nextElementSibling?.textContent).toContain('Orders')
  expect(within(map).getByLabelText('Loading databases')).toBeTruthy()
  expect(within(map).getByLabelText('Loading sites')).toBeTruthy()
  const summary = screen.getByLabelText('Hosting summary')
  expect(within(summary).getByText('3')).toBeTruthy()
  expect(within(summary).getByText('0 running')).toBeTruthy()
  for (const label of ['Apps', 'Domains', 'Databases']) {
    expect(within(summary).getByText(label).nextElementSibling?.textContent).toBe('Loading')
  }
  expect(within(screen.getByRole('region', { name: 'Needs attention' })).getByText('Orders')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Try again' }))
  expect(retryFailed).toHaveBeenCalledOnce()
})

it('does not announce an empty instance before sites and databases have loaded', () => {
  show({ databasesPending: true, sitesPending: true })
  expect(screen.queryByText('Nothing hosted yet')).toBeNull()
  expect(screen.getByLabelText('Loading databases')).toBeTruthy()
  expect(screen.getByLabelText('Loading sites')).toBeTruthy()
})

it('reserves the line gap for a pending linked app without drawing a speculative line', () => {
  const waiting = { sandbox, pending: true }
  const database = { id: 'db', name: 'Ledger', kind: 'postgres', status: 'ready', linked_apps: ['one'] }
  show({
    appsPending: true, total: 1,
    map: { ...empty, cards: [waiting], sandboxes: [waiting], databases: [database] },
  })
  const map = screen.getByLabelText('Hosting map')
  expect(map.querySelector('[data-apps]')).toBeTruthy()
  expect(map.querySelector('[data-resources]')).toBeTruthy()
  expect(map.querySelector('.hosting-lines')).toBeNull()
  expect(within(map).getByText('Ledger')).toBeTruthy()
})

const db = { id: 'db1', name: 'ledger', kind: 'postgres', status: 'ready', linked_apps: [] }
const live = { id: sandbox.id, name: 'Web', worker: false, status: 'Live', databases: [], release: { linkable: true } }
const connectable = {
  appsEnabled: true, targets: [sandbox], catalog: { can_link: true },
  map: { ...empty, cards: [live], apps: [live], databases: [db] },
}

it('offers a link only to a managed app and returns focus when cancelled', () => {
  show(connectable)
  expect(screen.getByText('Postgres, unused')).toBeTruthy()
  const trigger = screen.getByRole('button', { name: 'Connect ledger' })
  expect(trigger.closest('a')).toBeNull()
  fireEvent.click(trigger)
  expect(screen.getByText('Which app should use ledger?')).toBeTruthy()
  const choice = screen.getByRole('link', { name: /Use ledger here/ })
  expect(choice.getAttribute('href')).toBe('/hosting/apps/$sandboxId')
  fireEvent.keyDown(choice, { key: 'Escape' })
  expect(document.activeElement).toBe(trigger)
  expect(screen.queryByText('Use ledger here')).toBeNull()
})

it.each([
  { access: { ...access, deploy: false } },
  { targets: [] },
  { appTools: new Map([[sandbox.id, { appServices: false }]]) },
  { catalog: { can_link: false } },
  { map: { ...connectable.map, databases: [{ ...db, status: 'provisioning' }] } },
  { map: { ...connectable.map, apps: [{ ...live, release: { linkable: false } }] } },
  { scope: { editApp: () => true, editDatabase: () => false } },
])('does not offer a link when required access, a ready database or a managed target is missing (%#)', (overrides) => {
  show({ ...connectable, ...overrides })
  expect(screen.queryByRole('button', { name: 'Connect ledger' })).toBeNull()
})

it('distinguishes known, off-page and shared database users from bucket names', () => {
  show({ ...connectable, map: { ...connectable.map, databases: [
    { ...db, id: 'a', linked_apps: [live.id, live.id] },
    { ...db, id: 'b', linked_apps: ['hidden'] },
    { ...db, id: 'c', kind: 'redis', linked_apps: ['a', 'b'] },
  ], buckets: [{ id: 'f', name: 'files', enabled: true }] } })
  expect(screen.getByText('Postgres, used by Web')).toBeTruthy()
  expect(screen.getByText('Postgres, used by 1 app')).toBeTruthy()
  expect(screen.getByText('Redis, used by 2 apps')).toBeTruthy()
  expect(screen.getByText('Files')).toBeTruthy()
  expect(screen.queryByRole('button', { name: 'Connect ledger' })).toBeNull()
})

it('shows agent and bucket inventory independently for a reader without sandbox access', () => {
  show({
    access: { agents: true, storage: true }, total: undefined,
    map: { ...empty,
      agents: [{ id: 'a', name: 'Support', status: 'Live', model: 'anthropic/claude' }],
      buckets: [{ id: 'b', name: 'reports', enabled: true }],
    },
  })
  expect(screen.getByRole('link', { name: /Support/ }).getAttribute('href')).toBe('/deployments/agents/$agentId/overview')
  expect(screen.getByRole('link', { name: /reports/ }).getAttribute('href')).toBe('/storage/overview')
  expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
})

it('keeps data and apps separate and names real sandbox capacity', () => {
  show({
    agentsPending: true, bucketsPending: true,
    map: { ...empty, sandboxes: [{ sandbox: { ...sandbox, image: 'ubuntu:24.04', status: 'running',
      config: { cpuLimit: 2, memoryMb: 4096 } } }] },
  })
  expect(screen.getByLabelText('Loading agents')).toBeTruthy()
  expect(screen.getByLabelText('Loading buckets')).toBeTruthy()
  expect(screen.getByText('Sandbox, 2 vCPU, 4 GB').closest('[data-resources]')).toBeTruthy()
})

it('opens the first live HTTP app internally and displays its repository and ref', () => {
  const app = { ...live, host: 'web.invalid', release: { repo: 'team/site', ref: 'stable' } }
  const worker = { ...app, worker: true, name: 'Worker', id: 'other' }
  show({ map: { ...empty, apps: [worker, app], cards: [app] } })
  expect(screen.getByText('team/site, stable')).toBeTruthy()
  expect(screen.getByRole('link', { name: 'Open Web' }).getAttribute('href')).toBe('/hosting/apps/$sandboxId')
})

it('moves through additional inventories independently', () => {
  const agents = vi.fn()
  const buckets = vi.fn()
  show({
    agentPaging: { page: 0, next: true, onPage: agents },
    bucketPaging: { page: 2, next: false, onPage: buckets },
  })
  fireEvent.click(within(screen.getByRole('navigation', { name: 'Agents' })).getByRole('button', { name: 'Next page' }))
  fireEvent.click(within(screen.getByRole('navigation', { name: 'Buckets' })).getByRole('button', { name: 'Previous page' }))
  expect(agents).toHaveBeenCalledWith(1)
  expect(buckets).toHaveBeenCalledWith(1)
})
