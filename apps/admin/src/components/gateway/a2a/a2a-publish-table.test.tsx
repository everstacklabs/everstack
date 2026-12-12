// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { A2aPublishTable } from './a2a-publish-table'

vi.mock('@/hooks/auth', () => ({
    useSession: () => ({ data: { user: { organizations: [{ id: 'current' }] } } }),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gateway.example.test' }))
vi.mock('@tanstack/react-router', () => ({ Link: ({ children }: { children: string }) => <a>{children}</a> }))
vi.mock('@/hooks/deployments/use-agents', () => ({
    useAgents: () => ({
        data: [
            { id: 'one', name: 'Tester' },
            { id: 'two', name: 'Planner' },
        ],
    }),
}))
vi.mock('@/hooks/deployments/use-agent-deployments', () => ({
    useTenantDeployments: () => ({
        data: [
            { agentId: 'one', status: 'active' },
            { agentId: 'two', status: 'inactive' },
        ],
    }),
}))

afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
})

function mount({ accept = true, unavailable = false } = {}) {
    let enabled = false
    const fetch = vi.fn(async (url: string, init: RequestInit) => {
        if (init.method === 'PUT') {
            expect(url).toBe('https://gateway.example.test/api/interop/a2a/published/one')
            if (!accept) return new Response('{}', { status: 403 })
            enabled = JSON.parse(String(init.body)).enabled
            return new Response('{}')
        }
        if (unavailable) return new Response('{}', { status: 503 })
        return Response.json({ published: { one: enabled, two: true } })
    })
    vi.stubGlobal('fetch', fetch)
    const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const other = ['interop', 'a2a-published', 'other']
    client.setQueryData(other, { one: false })
    render(
        <QueryClientProvider client={client}>
            <A2aPublishTable />
        </QueryClientProvider>,
    )
    return { client, other, fetch }
}

it('enables publishing only on active deployments and copies the gateway URL after acceptance', async () => {
    const { client, other } = mount()
    const publish = await screen.findByRole('button', { name: 'Publish' })
    expect(screen.getByText(/Calls will fail/)).toBeTruthy()
    expect(screen.getAllByRole('button', { name: 'Unpublish' })).toHaveLength(1)
    fireEvent.click(publish)
    expect(await screen.findByText('https://gateway.example.test/a2a/agents/one/.well-known/agent.json')).toBeTruthy()
    expect(client.getQueryData(other)).toEqual({ one: false })
    fireEvent.change(screen.getByRole('textbox', { name: 'Search agents' }), { target: { value: 'PLAN' } })
    await waitFor(() => expect(screen.queryByText('Tester')).toBeNull())
    expect(screen.getByText('Planner')).toBeTruthy()
})

it('keeps the agent private when the gateway refuses to publish it', async () => {
    const { fetch } = mount({ accept: false })
    fireEvent.click(await screen.findByRole('button', { name: 'Publish' }))
    await waitFor(() => expect(fetch.mock.calls.length).toBeGreaterThanOrEqual(3))
    expect(await screen.findByRole('button', { name: 'Publish' })).toBeTruthy()
    expect(screen.queryByText(/agents\/one\//)).toBeNull()
})

it('offers a retry and hides changes when publication status cannot be read', async () => {
    const { fetch } = mount({ unavailable: true })
    fireEvent.click(await screen.findByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(fetch).toHaveBeenCalledTimes(2))
    expect(screen.queryByRole('button', { name: 'Publish' })).toBeNull()
})
