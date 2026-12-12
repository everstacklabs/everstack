// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useTraceSessions } from '@/hooks/observability/use-sessions'
import { Route } from '@/routes/observability/sessions'

vi.mock('@tanstack/react-router', async (importOriginal) => ({
  ...await importOriginal<typeof import('@tanstack/react-router')>(),
  // The route object is its options plus the hooks the page calls on it.
  createFileRoute: () => (options: object) => ({
    ...options,
    useSearch: () => ({ range: '24h' }),
    useNavigate: () => vi.fn(),
  }),
  useNavigate: () => vi.fn(),
}))
// The toolbar (window pill, search) has its own pieces; here only its count matters.
vi.mock('@/components/observability/identity-list-toolbar', async (importOriginal) => ({
  ...await importOriginal<typeof import('@/components/observability/identity-list-toolbar')>(),
  IdentityListToolbar: ({ count }: { count?: string }) => <span>{count}</span>,
}))
vi.mock('@/hooks/observability/use-sessions', () => ({ useTraceSessions: vi.fn() }))
vi.mock('@everstack/ui', () => ({ ui: { Badge: () => null } }))
vi.mock('@everstack/ui/components', () => ({ Button: () => null }))
vi.mock('@everstack/ui/rows', () => ({ SkelRows: () => null }))
vi.mock('@/components/layout/shell/list-empty', () => ({ ListEmpty: () => null }))
vi.mock('@/ui/table', () => ({
  ResponsiveTable: ({ enableVirtualization, onScrollNearEnd, isLoadingMore }: {
    enableVirtualization?: boolean; onScrollNearEnd?: () => void; isLoadingMore?: boolean
  }) => <button disabled={!enableVirtualization || !onScrollNearEnd || isLoadingMore} onClick={onScrollNearEnd}>Scroll near end</button>,
}))
afterEach(() => { cleanup(); vi.resetAllMocks() })

// The router mock exposes the page component for rendering without a router.
const Page = (Route as unknown as { component: (() => React.ReactNode) & { preload: () => Promise<void> } }).component

describe('sessions list scrolling', () => {
  it('enables table pagination, shows the total, and avoids duplicate/end requests', async () => {
    await Page.preload()
    const fetchNextPage = vi.fn()
    const data = { sessions: [{ sessionId: 'a' }], totalCount: 3, isLoading: false, fetchNextPage, hasNextPage: true, isFetchingNextPage: false }
    vi.mocked(useTraceSessions).mockReturnValue(data as unknown as ReturnType<typeof useTraceSessions>)
    const { rerender } = render(<Page />)
    expect(screen.getByText('1 of 3 sessions')).not.toBeNull()
    fireEvent.click(screen.getByRole('button'))
    expect(fetchNextPage).toHaveBeenCalledTimes(1)
    vi.mocked(useTraceSessions).mockReturnValue({ ...data, isFetchingNextPage: true } as unknown as ReturnType<typeof useTraceSessions>)
    rerender(<Page />)
    fireEvent.click(screen.getByRole('button'))
    vi.mocked(useTraceSessions).mockReturnValue({ ...data, hasNextPage: false } as unknown as ReturnType<typeof useTraceSessions>)
    rerender(<Page />)
    fireEvent.click(screen.getByRole('button'))
    expect(fetchNextPage).toHaveBeenCalledTimes(1)
  })
})
