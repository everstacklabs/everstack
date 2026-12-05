// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { EsqlFilterBar } from './esql-filter-bar'

// One controllable completion per test: resolve it with any reply.
let reply: ((text: string) => void) | null = null
const completions = vi.fn()

vi.mock('@/server/filter-assistant', () => ({
    getFilterModel: async () => ({ provider: 'openai', model: 'gpt-4o-mini' }),
    filterCompletion: () => (messages: unknown) => {
        completions(messages)
        return new Promise<string>((resolve) => {
            reply = resolve
        })
    },
}))

vi.mock('@tanstack/react-router', () => ({
    Link: ({ to, children, ...rest }: { to: string; children: React.ReactNode }) => (
        <a href={to} {...rest}>
            {children}
        </a>
    ),
}))

vi.mock('./esql-editor', () => ({ EsqlEditor: () => null }))

// The persisted history store needs real localStorage; nothing here reads it.
vi.mock('@/stores/esql-queries-store', () => ({
    useEsqlQueriesStore: (select: (s: { pushHistory: () => void }) => unknown) => select({ pushHistory: () => {} }),
}))

afterEach(() => {
    cleanup()
    reply = null
    completions.mockReset()
})

function setup(text = 'failed claude calls') {
    const navigate = vi.fn()
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
        <QueryClientProvider client={qc}>
            <EsqlFilterBar variant="row" search={{}} navigate={navigate} placeholder="Filter traces" aiFilters={{}} />
        </QueryClientProvider>,
    )
    const input = screen.getByPlaceholderText('Filter traces') as HTMLInputElement
    act(() => input.focus())
    fireEvent.change(input, { target: { value: text } })
    return { input, navigate }
}

const applied = (navigate: ReturnType<typeof vi.fn>) =>
    navigate.mock.calls.map(([o]) => (o as { search: { q?: string } }).search.q)

describe('EsqlFilterBar AI-written filters', () => {
    it('Clear all cancels a write in flight; its late reply is ignored', async () => {
        const { input, navigate } = setup()
        fireEvent.keyDown(input, { key: 'Enter', metaKey: true })
        await screen.findByText('Writing a filter…')
        await waitFor(() => expect(reply).not.toBeNull())

        fireEvent.click(screen.getByRole('button', { name: 'Clear all filters' }))
        expect(screen.queryByText('Writing a filter…')).toBeNull()
        expect(input.value).toBe('')

        await act(async () => reply!('status:error provider:anthropic'))
        expect(screen.queryByRole('button', { name: /^Apply/ })).toBeNull()

        // Enter in the now-empty bar applies nothing from the stale preview.
        navigate.mockClear()
        fireEvent.keyDown(input, { key: 'Enter' })
        expect(applied(navigate).filter(Boolean)).toEqual([])
    })

    it('hidden suggestions are not reachable from the failed panel', async () => {
        // "status" matches the Status field suggestion, so there is something to reach.
        const { input, navigate } = setup('failed calls by status')
        expect(screen.getByText('Status')).toBeTruthy()
        fireEvent.keyDown(input, { key: 'Enter', ctrlKey: true })
        await waitFor(() => expect(reply).not.toBeNull())
        await act(async () => reply!('NONE'))
        await screen.findByText('Couldn’t write a filter for that')

        // Arrow + Tab must not pick (or complete into) a suggestion behind the panel.
        fireEvent.keyDown(input, { key: 'ArrowDown' })
        fireEvent.keyDown(input, { key: 'Tab' })
        expect(input.value).toBe('failed calls by status')
        expect(screen.getByText('Couldn’t write a filter for that')).toBeTruthy()

        // Enter falls back to the text search of exactly what was typed.
        fireEvent.keyDown(input, { key: 'Enter' })
        expect(applied(navigate)).toEqual(['failed calls by status'])
        expect(screen.queryByText('Couldn’t write a filter for that')).toBeNull()
    })

    it('typing resets a failed attempt to the idle menu', async () => {
        const { input } = setup()
        fireEvent.keyDown(input, { key: 'Enter', metaKey: true })
        await waitFor(() => expect(reply).not.toBeNull())
        await act(async () => reply!('NONE'))
        await screen.findByText('Couldn’t write a filter for that')
        fireEvent.change(input, { target: { value: 'failed claude calls today' } })
        expect(screen.queryByText('Couldn’t write a filter for that')).toBeNull()
        expect(await screen.findByText('Write a filter for “failed claude calls today”')).toBeTruthy()
    })

    it('a pointerdown outside dismisses the panel without committing', async () => {
        const { input, navigate } = setup()
        fireEvent.keyDown(input, { key: 'Enter', metaKey: true })
        await screen.findByText('Writing a filter…')
        fireEvent.pointerDown(document.body)
        act(() => input.blur())
        // Past the bar's 140ms blur handler.
        await act(() => new Promise((r) => setTimeout(r, 200)))
        expect(screen.queryByText('Writing a filter…')).toBeNull()
        expect(input.value).toBe('failed claude calls')
        expect(navigate).not.toHaveBeenCalled()
    })
})
