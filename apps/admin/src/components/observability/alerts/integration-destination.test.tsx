// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { afterEach, beforeAll, afterAll, expect, it, vi } from 'vitest'
import { Route as Integrations } from '@/routes/settings/integrations'
import { NotificationTargetType } from '@/server/alerts'

const createTarget = vi.hoisted(() => vi.fn())
const targets = vi.hoisted(() => ({ current: { data: [] } as Record<string, unknown> }))
const gate = vi.hoisted(() => ({ isBlocked: false }))
vi.mock('@/hooks/observability/use-alerts', () => ({
    useOrganizationId: () => 'org',
    useNotificationTargets: () => targets.current,
    useCreateNotificationTarget: () => ({ mutateAsync: createTarget }),
    useUpdateNotificationTarget: () => ({}),
    useTestNotificationTarget: () => ({ reset: vi.fn() }),
}))
vi.mock('@/hooks/integrations/use-github', () => ({
    useGitHubInstallations: () => ({ data: [] }),
}))
vi.mock('@/hooks/ee/use-feature-gate', () => ({
}))
vi.mock('@/hooks/deployments/use-channels', () => ({
    useChannels: () => ({}), usePlatformChannels: () => ({}),
}))
beforeAll(() => {
    vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} unobserve() {} })
    // The page's view tabs slide with a motion check jsdom does not have.
    vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }))
})
afterAll(() => vi.unstubAllGlobals())
afterEach(() => {
    cleanup()
    targets.current = { data: [] }
    gate.isBlocked = false
})

async function renderIntegrations() {
    const root = createRootRoute()
    Object.assign(Integrations.options, {
        getParentRoute: () => root, path: '/settings/integrations', id: '/settings/integrations',
    })
    const router = createRouter({ routeTree: root.addChildren([Integrations]), history: createMemoryHistory({ initialEntries: ['/settings/integrations'] }) })
    await router.load()
    render(<QueryClientProvider client={new QueryClient()}><RouterProvider router={router} /></QueryClientProvider>)
}

it('reads a plan refusal as the plan, not as a failed check on every row', async () => {
    gate.isBlocked = true
    await renderIntegrations()
    expect((await screen.findAllByText('Not on your plan')).length).toBeGreaterThan(1)
    expect(screen.queryByText(/Couldn’t check/)).toBeNull()
    expect(screen.getByRole('button', { name: 'View Google Chat' })).toBeTruthy()
}, 20_000)

it('says a real failure once for the whole list', async () => {
    targets.current = { error: new Error('[unavailable] upstream down'), refetch: vi.fn() }
    await renderIntegrations()
    expect(await screen.findAllByText('Couldn’t check alert destinations')).toHaveLength(1)
    expect(screen.queryByText('Not on your plan')).toBeNull()
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy()
}, 20_000)

it('creates a Google Chat destination from its Integrations catalog entry', async () => {
    createTarget.mockResolvedValue({ target: { id: 'space' } })
    await renderIntegrations()
    fireEvent.click(await screen.findByRole('button', { name: 'Connect Google Chat' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Add Google Chat destination' }))
    fireEvent.change(screen.getByLabelText('Destination name'), { target: { value: 'Operations' } })
    fireEvent.change(screen.getByLabelText('Incoming webhook URL'), { target: { value: 'space-webhook' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create destination' }))
    expect(await screen.findByRole('button', { name: 'Add Google Chat destination' })).toBeTruthy()
}, 20_000)
