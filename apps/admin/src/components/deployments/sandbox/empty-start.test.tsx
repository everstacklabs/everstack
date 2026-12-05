// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))
vi.mock('@/hooks/deployments/use-agents', () => ({ useAgents: () => ({ data: [] }) }))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: () => true, isLoading: false }) }))
vi.mock('./use-sandbox-draft', () => ({
  useSandboxDraftOptions: () => ({
    templates: [{ id: 'tpl_ubuntu', slug: 'ubuntu', name: 'Ubuntu' }],
    limits: { sizes: [] },
    fixedSizes: false,
    machineClass: '',
    ready: true,
  }),
}))
// Shiki needs a real engine; a stand-in that colours every character is
// enough to show the SDK lines take their colours from it.
const highlighted: string[] = []
vi.mock('@/lib/shiki', () => ({
  highlightColors: async (code: string, _language: string, mode = 'dark') => {
    highlighted.push(mode)
    return Array.from(code, () => '#A6E3A1')
  },
}))

import { EmptyStart } from './empty-start'

// The sliding tab indicator measures itself; jsdom has no ResizeObserver.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver
window.matchMedia ??= ((query: string) => ({
  matches: false,
  media: query,
  onchange: null,
  addEventListener() {},
  removeEventListener() {},
  addListener() {},
  removeListener() {},
  dispatchEvent: () => false,
})) as typeof window.matchMedia

afterEach(() => {
  cleanup()
  document.documentElement.removeAttribute('data-theme')
})

const code = () => document.querySelector('.font-mono.text-\\[15px\\]') as HTMLElement
const colorOf = (text: string) =>
  Array.from(code().querySelectorAll<HTMLElement>('span[style]')).find((span) => span.textContent === text)?.style.color

describe('EmptyStart', () => {
  it('colours the evs command with the terminal tokens, which follow the theme', () => {
    render(<EmptyStart />)
    expect(colorOf('evs')).toBe('var(--term-blue)')
    expect(colorOf('--cpu')).toBe('var(--term-cyan)')
    expect(colorOf('1024')).toBe('var(--term-yellow)')
    expect(colorOf('allow')).toBe('var(--term-green)')
  })

  it('asks for the light palette once the app is light, and the dark one again after', async () => {
    highlighted.length = 0
    render(<EmptyStart />)
    await act(async () => {
      fireEvent.mouseDown(screen.getByRole('tab', { name: 'Node' }))
    })
    await waitFor(() => expect(highlighted.at(-1)).toBe('dark'))
    await act(async () => {
      document.documentElement.setAttribute('data-theme', 'light')
    })
    await waitFor(() => expect(highlighted.at(-1)).toBe('light'))
    await act(async () => {
      document.documentElement.setAttribute('data-theme', 'dark')
    })
    await waitFor(() => expect(highlighted.at(-1)).toBe('dark'))
  })

  it('offers the CLI and the Node, Python and Go SDKs', async () => {
    render(<EmptyStart />)
    for (const name of ['evs CLI', 'Node', 'Python', 'Go']) expect(screen.getByRole('tab', { name })).toBeTruthy()

    await act(async () => {
      fireEvent.mouseDown(screen.getByRole('tab', { name: 'Python' }))
    })
    await waitFor(() => expect(code().textContent).toContain('client.agents.sandboxes.create('))
    // The values stay buttons, coloured like the code around them.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Image' }).querySelector('span[style]')).toBeTruthy())

    await act(async () => {
      fireEvent.mouseDown(screen.getByRole('tab', { name: 'Go' }))
    })
    await waitFor(() => expect(code().textContent).toContain('client.Agents.Sandboxes.Create('))
  })
})
