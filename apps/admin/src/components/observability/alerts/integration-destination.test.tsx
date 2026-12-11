// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from '@tanstack/react-router'
import { afterEach, beforeAll, afterAll, expect, it, vi } from 'vitest'
import { Route as Integrations } from '@/routes/settings/integrations'
import { NotificationTargetType } from '@/server/alerts'

const createTarget = vi.hoisted(() => vi.fn())
vi.mock('@/hooks/observability/use-alerts', () => ({
    useOrganizationId: () => 'org',
    useNotificationTargets: () => ({ data: [] }),
    useCreateNotificationTarget: () => ({ mutateAsync: createTarget }),
    useUpdateNotificationTarget: () => ({}),
    useTestNotificationTarget: () => ({ reset: vi.fn() }),
}))
vi.mock('@/hooks/integrations/use-github', () => ({
    useGitHubInstallations: () => ({ data: [] }),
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
afterEach(cleanup)

it('creates a Google Chat destination from its Integrations catalog entry', async () => {
    const root = createRootRoute()
    Object.assign(Integrations.options, {
        getParentRoute: () => root, path: '/settings/integrations', id: '/settings/integrations',
    })
    const router = createRouter({ routeTree: root.addChildren([Integrations]), history: createMemoryHistory({ initialEntries: ['/settings/integrations'] }) })
    await router.load()
    createTarget.mockResolvedValue({ target: { id: 'space' } })
    render(<QueryClientProvider client={new QueryClient()}><RouterProvider router={router} /></QueryClientProvider>)
    fireEvent.click(await screen.findByRole('button', { name: 'Connect Google Chat' }))
    fireEvent.click(await screen.findByRole('button', { name: 'Add Google Chat destination' }))
    fireEvent.change(screen.getByLabelText('Destination name'), { target: { value: 'Operations' } })
    fireEvent.change(screen.getByLabelText('Incoming webhook URL'), { target: { value: 'space-webhook' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create destination' }))
    expect(await screen.findByRole('button', { name: 'Add Google Chat destination' })).toBeTruthy()
}, 20_000)
