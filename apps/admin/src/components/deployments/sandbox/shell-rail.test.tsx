// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ShellRail } from './shell-rail'

afterEach(cleanup)

const now = Math.floor(Date.now() / 1000)
const sessions = [
  { id: 'elsewhere', attached_clients: 1, idle_seconds: 5, created_unix: now - 3600 },
  { id: 'idle', attached_clients: 0, idle_seconds: 250, created_unix: now - 7200 },
]

function renderRail(overrides: Partial<Parameters<typeof ShellRail>[0]> = {}) {
  const props = {
    sandboxId: 'sbx', sessions, open: ['bg', 'mine'], activeId: 'mine', unread: ['bg'],
    onSelect: vi.fn(), onCreate: vi.fn(), onClose: vi.fn(), ...overrides,
  }
  render(<QueryClientProvider client={new QueryClient()}><ShellRail {...props} /></QueryClientProvider>)
  return props
}

const tile = (n: number) => screen.getByRole('button', { name: new RegExp(`^Shell ${n}\\b`) })

describe('ShellRail', () => {
  it('shows a tile for every shell: the ones the sandbox reports and the ones open in this tab', () => {
    renderRail()
    expect(screen.getAllByRole('button', { name: /^Shell \d/ })).toHaveLength(4)
    expect(tile(1).textContent).toContain('1 other')
    expect(tile(2).textContent).toContain('idle 4m')
    expect(tile(3).textContent).toContain('open')
    expect(tile(4).textContent).toContain('this tab')
    expect(tile(4).getAttribute('aria-current')).toBe('true')
  })

  it('counts shells on a sandbox that reports none', () => {
    renderRail({ sessions: [], open: ['a', 'b', 'c'], activeId: 'c', unread: [] })
    expect(screen.getAllByRole('button', { name: /^Shell \d/ })).toHaveLength(3)
  })

  it('draws an idle shell nobody is on with a dashed tile, and only that one', () => {
    renderRail()
    const dashed = [1, 2, 3, 4].filter((n) => tile(n).querySelector('.border-dashed'))
    expect(dashed).toEqual([2])
  })

  it('marks unseen output on a background shell, never on the one on screen', () => {
    renderRail({ unread: ['bg', 'mine'] })
    expect(tile(3).textContent).toContain('new output')
    expect(tile(4).textContent).not.toContain('new output')
  })

  it('does not fill the open shell white: it takes the selected-row surface', () => {
    renderRail()
    const face = tile(4).firstElementChild as HTMLElement
    expect(face.className).toContain('bg-[var(--es-press)]')
    expect(face.className).not.toMatch(/bg-brand-main-50|bg-white|bg-black/)
  })

  it('switches shells on click and opens a new one from the plus', () => {
    const props = renderRail()
    fireEvent.click(tile(2))
    expect(props.onSelect).toHaveBeenCalledWith('idle')
    fireEvent.click(screen.getByRole('button', { name: 'New shell' }))
    expect(props.onCreate).toHaveBeenCalledTimes(1)
  })

  it('ends a shell only this tab holds by letting go of it, after a confirm', () => {
    const props = renderRail()
    fireEvent.click(screen.getAllByRole('button', { name: 'End shell' })[2])
    expect(props.onClose).not.toHaveBeenCalled()
    // With the confirm open the rail is inert, so this is the confirm's own button.
    fireEvent.click(screen.getByRole('button', { name: 'End shell' }))
    expect(props.onClose).toHaveBeenCalledWith('bg')
  })
})
