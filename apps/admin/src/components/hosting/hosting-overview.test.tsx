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
const empty = { apps: [], databases: [], sites: [], sandboxes: [] }
const sandbox = { id: 'one', name: 'Invoicing', status: 'stopped' }

function show(overrides: object, page = 0) {
  const onPage = vi.fn()
  const retryFailed = vi.fn()
  const refresh = vi.fn()
  read.mockReturnValue({
    access, map: empty, targets: [], problems: [], total: 0, running: 0,
    refresh, retryFailed, ...overrides,
  })
  render(<HostingOverview page={page} onPage={onPage} />)
  return { onPage, retryFailed, refresh }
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
  expect(screen.getByText(/Choose Add, then New sandbox/)).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Add' })).toBeTruthy()
})

it('does not offer creation or misleading instructions to a reader', () => {
  show({ access: { ...access, create: false, deploy: false, publish: false } })
  expect(screen.getByText('Read only')).toBeTruthy()
  expect(screen.queryByText(/Choose Add/)).toBeNull()
  expect(screen.queryByRole('button', { name: 'Add' })).toBeNull()
})

it('distinguishes access denied from an empty account', () => {
  show({ access: {} })
  expect(screen.getByText('No hosting access')).toBeTruthy()
  expect(screen.queryByText('Nothing hosted yet')).toBeNull()
})

it('keeps the sandbox when hosting is off and omits unavailable figures', () => {
  const { refresh } = show({
    appsOff: true, sitesOff: true, total: 1,
    map: { ...empty, sandboxes: [{ sandbox }] },
  })
  expect(screen.getByText('App and site hosting are off for this instance.')).toBeTruthy()
  expect(screen.getByRole('link', { name: /Invoicing/ })).toBeTruthy()
  const strip = screen.getByLabelText('Hosting summary')
  expect(Array.from(strip.querySelectorAll('dt'), (label) => label.textContent)).toEqual(['Sandboxes'])
  expect(within(strip).getByText('1')).toBeTruthy()
  expect(within(strip).getByText('0 running')).toBeTruthy()
  fireEvent.click(screen.getByRole('button', { name: 'Refresh map' }))
  expect(refresh).toHaveBeenCalledOnce()
})

it('keeps available cards during partial failures, flags real problems and retries', () => {
  const { retryFailed, onPage } = show({
    appsEnabled: true, problems: ['sites'], total: 50,
    map: {
      ...empty,
      sandboxes: [{ sandbox, failed: true }],
      apps: [{ id: 'two', name: 'Orders', databases: [], status: 'Unhealthy', attention: 'Health check failed' }],
    },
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
