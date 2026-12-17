// @vitest-environment jsdom
import { HostingRedesign } from '@/lib/hosting-redesign'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { Route } from './overview'

const storage = vi.hoisted(() => ({
    configs: vi.fn(),
    pages: vi.fn(),
    usage: vi.fn(),
}))
vi.mock('@tanstack/react-router', async (importOriginal) => ({
    ...await importOriginal<typeof import('@tanstack/react-router')>(),
    useLocation: () => window.location.hash.slice(1),
}))
vi.mock('@/hooks/settings/use-storage', () => ({
    useStorageConfigs: storage.configs,
    useStoragePages: storage.pages,
    useStorageUsage: storage.usage,
    useDeleteStorageConfig: () => ({}),
    useDeleteObject: () => ({}),
    useDownloadObject: () => ({}),
    useSyncObjects: () => ({}),
}))
vi.mock('@/hooks/storage/use-file-upload', () => ({ useFileUpload: () => ({}) }))
vi.mock('@/hooks/auth', () => ({ usePermissions: () => ({ can: () => false }), useSignOut: vi.fn() }))
vi.mock('@/hooks/use-hosting-capabilities', () => ({
    useHostingIdentity: () => ['base', 'org', 'user'],
    hostingCapabilitiesQuery: () => ({ queryKey: ['hosting-capabilities'], queryFn: () => null }),
}))
vi.mock('@iconify/react', () => ({ Icon: () => null }))

beforeAll(async () => {
    await Route.options.component?.preload?.()
}, 30_000)
beforeEach(() => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    storage.configs.mockReturnValue({ isLoading: true })
    storage.pages.mockReturnValue({ isLoading: true })
    storage.usage.mockReturnValue({ isLoading: true })
})
afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
    vi.clearAllMocks()
})

it('highlights the linked bucket after the catalog arrives', async () => {
    const Page = Route.options.component!
    const previous = HTMLElement.prototype.scrollIntoView
    const scroll = vi.fn()
    HTMLElement.prototype.scrollIntoView = scroll
    window.location.hash = '#bucket-b'
    try {
        const { rerender } = render(<HostingRedesign value={true}><Page /></HostingRedesign>)
        await screen.findByRole('status', { name: 'Loading buckets' })
        storage.configs.mockReturnValue({ isSuccess: true, data: [
            { id: 'a', bucket: 'exports', enabled: true },
            { id: 'b', bucket: 'assets', enabled: true },
        ] })
        rerender(<HostingRedesign value={true}><Page /></HostingRedesign>)
        expect(screen.getByText('assets').closest('[aria-current="location"]')?.id).toBe('bucket-b')
        expect(scroll).toHaveBeenCalledWith({ block: 'center' })
    } finally {
        window.location.hash = ''
        HTMLElement.prototype.scrollIntoView = previous
    }
})

it('keeps ordinary bucket rows even with a Hosting fragment when the rollout is off', async () => {
    const Page = Route.options.component!
    storage.configs.mockReturnValue({ isSuccess: true, data: [{ id: 'a', bucket: 'exports', enabled: true }] })
    window.location.hash = '#bucket-a'
    try {
        render(<HostingRedesign value={false}><Page /></HostingRedesign>)
        expect((await screen.findByText('exports')).closest('[aria-current="location"]')).toBeNull()
        expect(document.getElementById('bucket-a')).toBeNull()
    } finally {
        window.location.hash = ''
    }
})

it.each([[true, true], [true, false], [false, true]])('labels shared quota only for listed bucket readers (%s, %s)',
    async (listed, buckets) => {
        const Page = Route.options.component!
        storage.usage.mockReturnValue({ data: { bytesUsed: 1024n, bytesQuota: 4096n, objectCount: 2 } })
        const client = new QueryClient()
        client.setQueryData(['hosting-capabilities'], {
            enabled: true, redesign: true, feature: (name: string) => name === 'buckets' && buckets,
        })
        render(<QueryClientProvider client={client}><HostingRedesign value={listed}><Page /></HostingRedesign></QueryClientProvider>)
        await screen.findByText('1 KB of 4 KB used')
        expect(!!screen.queryByText('Includes project buckets')).toBe(listed && buckets)
        expect(client.isFetching()).toBe(0)
    })

it('replaces the quota and bucket placeholders independently as the requests finish', async () => {
    const Page = Route.options.component!
    const { rerender } = render(<Page />)
    const loading = await screen.findByRole('status', { name: 'Loading buckets' })
    expect(within(loading).queryByRole('button')).toBeNull()
    expect(screen.getByRole('status', { name: 'Loading usage' })).toBeTruthy()
    expect(screen.queryByText('Connect your first bucket')).toBeNull()

    storage.usage.mockReturnValue({ data: { bytesUsed: 1024n, bytesQuota: 4096n, objectCount: 2 } })
    rerender(<Page />)
    expect(screen.getByText('1 KB of 4 KB used')).toBeTruthy()
    expect(screen.queryByRole('status', { name: 'Loading usage' })).toBeNull()
    expect(screen.getByRole('status', { name: 'Loading buckets' })).toBe(loading)

    storage.configs.mockReturnValue({ isSuccess: true, data: [{ id: 'a', bucket: 'exports', enabled: true }] })
    rerender(<Page />)
    expect(screen.queryByRole('status')).toBeNull()
    fireEvent.click(screen.getByText('exports'))
    expect(screen.getByRole('status', { name: 'Loading files' })).toBeTruthy()
    expect(screen.queryByText('No files here')).toBeNull()
    expect(screen.getByRole('searchbox', { name: 'Search files' })).toBeTruthy()
    storage.pages.mockReturnValue({ isSuccess: true, data: { pages: [{ objects: [] }] } })
    rerender(<Page />)
    expect(screen.queryByRole('status', { name: 'Loading files' })).toBeNull()
    expect(screen.getByText('No files here')).toBeTruthy()
})
