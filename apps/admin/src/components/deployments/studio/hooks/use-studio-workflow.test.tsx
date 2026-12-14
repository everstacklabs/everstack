// @vitest-environment jsdom

import { Code, ConnectError } from '@everstack/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, cleanup, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useAutosave } from '@/hooks/deployments/use-autosave'
import { useStudioStore } from '@/stores/studio-store'
import { useStudioWorkflow } from './use-studio-workflow'

const api = vi.hoisted(() => ({
    getWorkflow: vi.fn(),
    getWorkflowAtVersion: vi.fn(),
    createWorkflow: vi.fn(),
    saveWorkflowDraft: vi.fn(),
    navigate: vi.fn(),
    session: vi.fn(),
}))

vi.mock('@/server/workflows', () => api)
vi.mock('@/hooks/auth/use-auth', () => ({ useSession: api.session }))
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => api.navigate, useBlocker: vi.fn() }))

const runtime = window as Window & { __env?: { INSTANCE_ID: string; ORGANIZATION_ID: string } }
const workflow = {
    id: 'wf', name: 'Triage', description: '', enabled: false, version: 3, tenantId: 'instance',
    nodes: [{ id: 'start', type: 'start', label: 'Start', position: { x: 42, y: 30 } }], edges: [],
}
let client: QueryClient
function wrapper({ children }: { children: ReactNode }) {
    return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

beforeEach(() => {
    client = new QueryClient({ defaultOptions: { queries: { retryDelay: 0 } } })
    runtime.__env = { INSTANCE_ID: 'instance', ORGANIZATION_ID: 'owner' }
    api.session.mockReturnValue({
        data: { authenticated: true, user: { organizations: [{ id: 'org' }, { id: 'owner' }] } },
        isLoading: false,
    })
    api.getWorkflow.mockResolvedValue({ workflow })
})

afterEach(() => {
    cleanup()
    client.clear()
    delete runtime.__env
    useStudioStore.getState().reset()
    vi.resetAllMocks()
})

it('opens the managed instance draft and its published snapshot, regardless of organization order', async () => {
    api.getWorkflow.mockResolvedValue({ workflow: { ...workflow, enabled: true } })
    api.getWorkflowAtVersion.mockResolvedValue({ workflow: { ...workflow, name: 'Published', enabled: true } })
    const { result } = renderHook(() => useStudioWorkflow('wf'), { wrapper })
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(api.getWorkflow).toHaveBeenCalledWith('wf', 'instance')
    expect(api.getWorkflowAtVersion).toHaveBeenCalledWith('wf', 'instance', 3)
    expect(useStudioStore.getState()).toMatchObject({
        tenantId: 'instance', name: 'Triage', nodes: [{ position: { x: 42, y: 30 } }],
        publishedSnapshot: { name: 'Published' },
    })
})

it('keeps a newly autosaved canvas mounted while its first read is still pending', async () => {
    api.createWorkflow.mockResolvedValue({ workflow: { id: 'wf', tenantId: 'instance', version: 1, enabled: false } })
    const editor = renderHook(() => useAutosave(), { wrapper })
    await act(async () => {
        useStudioStore.getState().setName('Local draft')
        await editor.result.current.flush()
    })
    expect(api.navigate).toHaveBeenCalledWith(expect.objectContaining({ params: { workflowId: 'wf' } }))
    editor.unmount()
    let finishRead!: () => void
    api.getWorkflow.mockReturnValue(new Promise((resolve) => {
        finishRead = () => resolve({ workflow })
    }))
    const { result } = renderHook(() => useStudioWorkflow('wf'), { wrapper })
    expect(result.current.ready).toBe(true)
    expect(api.createWorkflow).toHaveBeenCalledWith(expect.objectContaining({ tenantId: 'instance' }))
    finishRead()
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(useStudioStore.getState().name).toBe('Local draft')
})

it('uses the session organization for self-hosted workflows', async () => {
    delete runtime.__env
    api.getWorkflow.mockResolvedValue({ workflow: { ...workflow, tenantId: 'org' } })
    const { result } = renderHook(() => useStudioWorkflow('wf'), { wrapper })
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(api.getWorkflow).toHaveBeenCalledWith('wf', 'org')
})

it.each([{ tenantId: 'other' }, { id: 'wrong-id' }, { tenantId: '' }])('reports an unexpected workflow without opening it: %o', async (override) => {
    useStudioStore.setState({ tenantId: 'org', workflowId: 'wf', name: 'Previous tenant' })
    api.getWorkflow.mockResolvedValue({ workflow: { ...workflow, ...override } })
    const { result } = renderHook(() => useStudioWorkflow('wf'), { wrapper })
    await waitFor(() => expect(result.current.error).toBeInstanceOf(Error))
    expect(result.current.ready).toBe(false)
    expect(result.current.isLoading).toBe(false)
    expect(useStudioStore.getState().name).toBe('Previous tenant')
})

it('waits for the session and reports a missing workspace instead of spinning indefinitely', async () => {
    api.session.mockReturnValue({ isLoading: true })
    const { result, rerender } = renderHook(() => useStudioWorkflow('wf'), { wrapper })
    expect(result.current.isLoading).toBe(true)
    expect(api.getWorkflow).not.toHaveBeenCalled()
    delete runtime.__env
    api.session.mockReturnValue({ data: { authenticated: true, user: { organizations: [] } }, isLoading: false })
    rerender()
    expect(result.current.isLoading).toBe(false)
    expect(result.current.error).toBeInstanceOf(Error)
    expect(api.getWorkflow).not.toHaveBeenCalled()
})

it('discards the previous canvas when the same ID opens on another instance', async () => {
    const { result, rerender } = renderHook(() => useStudioWorkflow('wf'), { wrapper })
    await waitFor(() => expect(result.current.ready).toBe(true))
    runtime.__env = { INSTANCE_ID: 'second', ORGANIZATION_ID: 'owner' }
    api.getWorkflow.mockResolvedValue({ workflow: { ...workflow, tenantId: 'second', name: 'Another draft' } })
    rerender()
    expect(result.current.ready).toBe(false)
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(api.getWorkflow).toHaveBeenLastCalledWith('wf', 'second')
    expect(useStudioStore.getState()).toMatchObject({ name: 'Another draft', tenantId: 'second' })
})

it('opens a legacy published workflow without retrying a missing version snapshot', async () => {
    api.getWorkflow.mockResolvedValue({ workflow: { ...workflow, enabled: true } })
    api.getWorkflowAtVersion.mockRejectedValue(new ConnectError('version not found', Code.NotFound))
    const { result } = renderHook(() => useStudioWorkflow('wf'), { wrapper })
    await waitFor(() => expect(result.current.ready).toBe(true))
    expect(api.getWorkflowAtVersion).toHaveBeenCalledTimes(1)
    expect(useStudioStore.getState()).toMatchObject({ tenantId: 'instance', enabled: true, version: 3 })
})
