// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { SandboxUsageTab } from './usage-tab'
import { ui } from '@everstack/ui'

const list = vi.hoisted(() => vi.fn())
vi.mock('@/server/sandbox', () => ({ listSandboxUsage: list }))
vi.mock('@/hooks/auth/use-auth', () => ({ useSession: () => ({}) }))
vi.mock('@/hooks/auth', () => ({ useSignOut: vi.fn() }))
vi.mock('@iconify/react', () => ({ Icon: () => null }))

beforeEach(() => {
  vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date('2026-03-31T23:55:00Z'))
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  list.mockReset()
})

it('reserves the mobile sort control while loading without exposing placeholder rows as controls', async () => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(390)
  list.mockReturnValue(new Promise(() => {}))
  render(<QueryClientProvider client={new QueryClient()}><SandboxUsageTab /></QueryClientProvider>)
  const loading = screen.getByRole('status', { name: 'Loading usage' })
  await waitFor(() => expect(loading.querySelector('[data-slot="table-record"]')).toBeTruthy())
  const sort = loading.querySelector<HTMLSelectElement>('[aria-label="Sort rows"]')
  expect(sort?.value).toBe('desc:cost')
  expect(sort?.closest('[inert][aria-hidden="true"]')).toBeTruthy()
  expect(screen.queryByRole('combobox', { name: 'Sort rows' })).toBeNull()
})

it('uses the console calendar and keeps the report in UTC through year changes and lifetime mode', async () => {
  list.mockResolvedValue({ total: 0, rows: [] })
  render(<QueryClientProvider client={new QueryClient()}><SandboxUsageTab /></QueryClientProvider>)
  expect(document.querySelector('input[type="month"]')).toBeNull()
  expect((await screen.findByText('No compute usage'))).toBeTruthy()
  const open = () => fireEvent.click(screen.getByRole('button', { name: /Usage month in UTC/ }))
  open()
  const dialog = await screen.findByRole('dialog', { name: 'Choose usage month' })
  expect(dialog.querySelector('[data-slot="calendar"]')).toBeTruthy()
  const calendar = within(dialog)
  const selected = calendar.getByRole('button', { pressed: true })
  expect(selected.textContent).toBe(new Date('2026-03-01').toLocaleDateString(undefined, { month: 'short', timeZone: 'UTC' }))
  expect(dialog.querySelectorAll('[aria-pressed]:disabled')).toHaveLength(9)
  fireEvent.click(calendar.getByRole('button', { name: 'Previous year' }))
  expect(dialog.querySelectorAll('[aria-pressed]:disabled')).toHaveLength(0)
  expect(list).toHaveBeenCalledTimes(1)
  fireEvent.click(dialog.querySelectorAll('[aria-pressed]')[11])
  await waitFor(() => expect(list.mock.calls.at(-1)?.[0]).toMatchObject({ month: '2025-12', offset: 0 }))
  expect(screen.queryByRole('dialog')).toBeNull()
  open()
  fireEvent.click(await screen.findByRole('button', { name: 'This month' }))
  await waitFor(() => expect(list.mock.calls.at(-1)?.[0]).toMatchObject({ month: '2026-03' }))
  fireEvent.mouseDown(screen.getByRole('tab', { name: 'Lifetime' }), { button: 0 })
  await waitFor(() => expect(list.mock.calls.at(-1)?.[0]).toMatchObject({ month: 'all' }))
  expect(screen.queryByRole('button', { name: /Usage month in UTC/ })).toBeNull()
})

it('supports keyboard selection and respects the first and last available months', () => {
  const onSelect = vi.fn()
  render(<ui.MonthCalendar min="1970-01" max="1970-05" value="1970-01" onSelect={onSelect} />)
  expect((screen.getByRole('button', { name: 'Previous year' }) as HTMLButtonElement).disabled).toBe(true)
  expect((screen.getByRole('button', { name: 'Next year' }) as HTMLButtonElement).disabled).toBe(true)
  const months = document.querySelectorAll('button[aria-pressed]')
  fireEvent.keyDown(months[0], { key: 'ArrowDown' })
  expect(document.activeElement).toBe(months[3])
  expect(months[3].getAttribute('tabindex')).toBe('0')
  expect(months[0].getAttribute('tabindex')).toBe('-1')
  fireEvent.keyDown(months[3], { key: 'End' })
  expect(document.activeElement).toBe(months[4])
  expect(Array.from(document.querySelectorAll('button[aria-pressed][tabindex="0"]'))).toEqual([months[4]])
  fireEvent.click(months[5])
  expect(onSelect).not.toHaveBeenCalled()
  fireEvent.click(months[4])
  expect(onSelect).toHaveBeenCalledWith('1970-05')
})
