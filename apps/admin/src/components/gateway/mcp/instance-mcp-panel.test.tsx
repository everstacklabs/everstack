// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, expect, it, vi } from 'vitest'
import { MCP_CLIENTS } from '@/lib/interop/client-config'
import { InstanceMcpPanel } from './instance-mcp-panel'

vi.mock('@/hooks/auth', () => ({
    useSession: () => ({ data: { user: { organizations: [{ id: 'current' }] } } }),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://instance.test' }))
vi.mock('@tanstack/react-router', () => ({ Link: ({ children }: { children: string }) => <a>{children}</a> }))

afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
})

function mount({ writable = true, accept = true, fail = false, legacy = false, gate = false as boolean | null } = {}) {
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
    vi.stubGlobal('ResizeObserver', class {
        observe() {}
        unobserve() {}
        disconnect() {}
    })
    const copy = vi.fn(async () => {})
    vi.stubGlobal('navigator', Object.assign(Object.create(navigator), { clipboard: { writeText: copy } }))
    const tools: Record<string, boolean> = { everstack_echo: false, agent_create: false }
    const catalog = [
        { name: 'everstack_echo', description: 'Echo', inputSchema: { properties: { message: { type: 'string' } }, required: ['message'] } },
        { name: 'everstack_check', description: 'Check progress', inputSchema: {} },
        { name: 'agent_create', description: 'Create an agent', inputSchema: {}, requires_write_tools: true, requires_full_key: true },
        { name: 'sandbox_stop', description: 'Stop a sandbox', inputSchema: {}, requires_write_tools: true, requires_full_key: true },
    ]
    const writes: [string, boolean][] = []
    const fetch = vi.fn(async (url: string, init: RequestInit) => {
        if (url === '/api/access/me') return Response.json({ enforced: true, permissions: writable ? ['mcp.view', 'mcp.write'] : ['mcp.view'] })
        if (url.endsWith('/adk/status')) return Response.json({ enabled: false })
        if (init.method === 'PUT') {
            const { enabled } = JSON.parse(String(init.body))
            writes.push([url, enabled])
            if (!accept) return new Response('{}', { status: 403 })
            const name = url.split('/').pop()!
            tools[name] = enabled
            if (name === 'mcp_write_tools_enabled') gate = enabled
            return Response.json({ tool: name, enabled })
        }
        if (fail) return new Response('{}', { status: 503 })
        return Response.json({ tools, catalog: legacy ? undefined : catalog, write_tools_enabled: gate ?? undefined })
    })
    vi.stubGlobal('fetch', fetch)
    const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } })
    const otherKey = ['interop', 'mcp-tools', 'other', 'https://other.test']
    const otherState = { tools: { everstack_echo: false } }
    client.setQueryData(otherKey, otherState, { updatedAt: Date.now() })
    render(<QueryClientProvider client={client}><InstanceMcpPanel /></QueryClientProvider>)
    return { writes, copy, client, otherKey, otherState }
}

it('shows the actual catalog and copies client setup, calls and schemas without executing anything', async () => {
    const { copy, writes } = mount()
    expect(await screen.findByText('1 of 4 enabled')).toBeTruthy()
    for (const client of MCP_CLIENTS) {
        const logo = screen.getByRole('tab', { name: client.label }).querySelector('img')
        expect(logo?.getAttribute('src')).toMatch(/^\//)
        expect(logo?.alt).toBe('')
    }
    expect(screen.queryByRole('switch', { name: 'Expose memory_store' })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Copy instance MCP endpoint' }))
    expect(copy).toHaveBeenLastCalledWith('https://instance.test/mcp')
    fireEvent.mouseDown(screen.getByRole('tab', { name: 'Grok Build' }), { button: 0 })
    fireEvent.click(screen.getByRole('button', { name: 'Copy Grok Build configuration' }))
    expect(copy).toHaveBeenLastCalledWith(expect.stringContaining('${env:EVERSTACK_API_KEY}'))
    fireEvent.click(screen.getByRole('button', { name: 'everstack_echo call and schema' }))
    fireEvent.click(screen.getByRole('button', { name: 'Copy everstack_echo call' }))
    expect(copy).toHaveBeenLastCalledWith(expect.stringContaining('"method": "tools/call"'))
    fireEvent.mouseDown(screen.getByRole('tab', { name: 'Input schema' }), { button: 0 })
    fireEvent.click(screen.getByRole('button', { name: 'Copy everstack_echo input schema' }))
    expect(copy).toHaveBeenLastCalledWith(expect.stringContaining('"required"'))
    expect(writes).toEqual([])
})

it('confirms group access, preserves individual choices and limits edits to this instance', async () => {
    const { writes, client, otherKey, otherState } = mount()
    const gate = await screen.findByRole('switch', { name: 'Allow agent and sandbox changes' })
    const stop = screen.getByRole('switch', { name: 'Expose sandbox_stop' })
    expect(stop.hasAttribute('disabled')).toBe(true)
    fireEvent.click(gate)
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(writes).toEqual([])
    fireEvent.click(gate)
    fireEvent.click(screen.getByRole('button', { name: 'Allow changes' }))
    await waitFor(() => expect(stop.getAttribute('aria-checked')).toBe('true'))
    expect(screen.getByRole('switch', { name: 'Expose agent_create' }).getAttribute('aria-checked')).toBe('false')
    const echo = screen.getByRole('switch', { name: 'Expose everstack_echo' })
    await waitFor(() => expect(echo.hasAttribute('disabled')).toBe(false))
    fireEvent.click(echo)
    await waitFor(() => expect(echo.getAttribute('aria-checked')).toBe('true'))
    expect(writes).toEqual([
        ['https://instance.test/api/interop/mcp/tools/mcp_write_tools_enabled', true],
        ['https://instance.test/api/interop/mcp/tools/everstack_echo', true],
    ])
    expect(client.getQueryData(otherKey)).toEqual(otherState)
})

it('keeps rejected changes off and does not assume an unknown group is enabled', async () => {
    const { writes } = mount({ accept: false, gate: null })
    const echo = await screen.findByRole('switch', { name: 'Expose everstack_echo' })
    fireEvent.click(echo)
    await waitFor(() => expect(writes.length).toBe(1))
    await waitFor(() => expect(echo.hasAttribute('disabled')).toBe(false))
    expect(echo.getAttribute('aria-checked')).toBe('false')
    expect(screen.getByRole('switch', { name: 'Expose sandbox_stop' }).hasAttribute('disabled')).toBe(true)
    expect(screen.getByRole('button', { name: 'Retry status' })).toBeTruthy()
})

it('lets a viewer search and inspect tools without changing access', async () => {
    mount({ writable: false })
    await screen.findByText(/read-only access/)
    expect(screen.getAllByRole('switch').every((s) => s.hasAttribute('disabled'))).toBe(true)
    fireEvent.change(screen.getByRole('textbox', { name: 'Search instance tools' }), { target: { value: 'progress' } })
    await waitFor(() => expect(screen.queryByText('everstack_echo')).toBeNull())
    expect(screen.getByText('everstack_check')).toBeTruthy()
})

it.each([{ fail: true }, { legacy: true }])('keeps setup usable without inventing enabled tools on %o', async (options) => {
    vi.spyOn(console, 'error').mockImplementation(() => {})
    mount(options)
    await screen.findByText(/Could not load instance tools|Update the gateway/)
    expect(screen.queryByRole('switch')).toBeNull()
    expect(screen.getByRole('button', { name: 'Copy instance MCP endpoint' })).toBeTruthy()
})
