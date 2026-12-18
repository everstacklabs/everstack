import { useEffect, useReducer } from 'react'
import { queryOptions, useInfiniteQuery, useQueries, useQueryClient } from '@tanstack/react-query'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { utcMonth } from '@/server/hosting-prices'
import { readProjectUsage, readUsageHome, UsageError, type UsageFilters, type UsagePage, type UsageScope } from '@/server/hosting-usage'
import { useProjectCapabilities } from './use-projects'

function monthEnd(month: string) {
  const start = new Date(month + '-01T00:00:00Z')
  return Date.UTC(start.getUTCFullYear(), start.getUTCMonth() + 1, 1)
}

// The parent holding the scope may not render when its child's report is
// refreshed. Expire the query key at midnight UTC even on a quiet page.
function useCurrentMonth(enabled: boolean) {
  const [, tick] = useReducer((value) => value + 1, 0)
  const current = utcMonth()
  useEffect(() => {
    if (!enabled) return
    let timer: number
    function check() {
      const remaining = monthEnd(current) - Date.now()
      if (remaining <= 0) tick()
      else timer = window.setTimeout(check, Math.min(remaining, 2_147_483_647))
    }
    check()
    return () => window.clearTimeout(timer)
  }, [enabled, current])
  return current
}

// Home and Overview observe the shell's existing Hosting decision. A failed
// refresh retains TanStack data, so check status as well as the feature bit.
export function useUsageAccess(load = false) {
  const key = useHostingKey()
  const [base, org, user] = key
  const redesign = useHostingRedesign()
  const access = useMyAccess()
  const reader = redesign && !!user && base === getApiBaseUrl() && org === getActiveOrgId()
    && access.isSuccess && !access.data.unavailable
    && (!access.data.enforced || access.data.permissions.includes('sandboxes.read'))
  const caps = useProjectCapabilities(load && reader)
  const offered = caps.isSuccess && caps.data.redesign && caps.data.enabled && caps.data.feature?.('usage') === true
  const allowed = reader && offered
  const currentMonth = useCurrentMonth(allowed)
  const scope = allowed ? { base, org, currentMonth, prices: caps.data.feature?.('show_prices') === true } : null
  const pending = redesign && !!user && ((access.isPending && (caps.isPending || offered)) || (reader && caps.isPending))
  return { key, scope, caps, pending }
}

// Every refresh is a full ledger read. TanStack never starts a second
// fetch while one is in flight, and a hidden tab does not poll. After a
// failure, wait five minutes (or Try again, or focus) instead of repeating
// the same read every minute.
function refetchInterval({ state }: { state: { status: string } }) {
  return state.status === 'error' ? 300_000 : 60_000
}

function options(scope: UsageScope) {
  const nextMonth = monthEnd(scope.currentMonth)
  return {
    retry: false,
    gcTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: 'always',
    refetchInterval,
    staleTime: ({ state }: { state: { dataUpdatedAt: number } }) => Math.min(75_000, nextMonth - state.dataUpdatedAt),
  } as const
}

// Removing the observer also cancels an in-flight request on revocation.
export function useHomeUsage(ready: boolean) {
  const { key, scope } = useUsageAccess()
  const queries = scope && ready ? [queryOptions({
    ...options(scope), queryKey: ['hosting-usage', ...key, 'home', scope.currentMonth, scope.prices],
    queryFn: ({ signal }) => readUsageHome(scope, signal),
  })] : []
  const [query] = useQueries({ queries })
  const data = query?.isSuccess && query.isFetchedAfterMount && !query.isStale ? query.data : undefined
  return scope && ready ? { data, error: query?.isError, retry: query?.refetch } : undefined
}

export function useOverviewUsage(projectId: string) {
  const { key, scope } = useUsageAccess()
  const queries = scope ? [queryOptions({
    ...options(scope), queryKey: ['hosting-usage', ...key, 'summary', projectId, scope.currentMonth, scope.prices],
    queryFn: ({ signal }) => readProjectUsage(scope, projectId, {}, signal, 'summary'),
  })] : []
  const [query] = useQueries({ queries })
  const data = query?.isSuccess && query.isFetchedAfterMount && !query.isStale ? query.data : undefined
  return scope ? { data, error: query?.isError, retry: query?.refetch } : undefined
}

export function useProjectUsage(scope: UsageScope, projectId: string, filters: UsageFilters) {
  const client = useQueryClient()
  const key = useHostingKey()
  const queryKey = ['hosting-usage', ...key, 'detail', projectId, scope.currentMonth, scope.prices, filters]
  const query = useInfiniteQuery({
    ...options(scope), queryKey,
    initialPageParam: undefined as UsagePage | undefined,
    queryFn: ({ pageParam, signal }) => readProjectUsage(scope, projectId, filters, signal, pageParam),
    getNextPageParam: ({ next, revision }) => next ? { after: next, revision } : undefined,
  })
  // A cursor belongs to one visible snapshot. Discard the entire chain
  // before restarting. A failure on the first page goes to the retry UI.
  const changed = query.error instanceof UsageError && query.error.status === 409 && !!query.data
  // Changing filters reuses this observer. A warm cache entry skips
  // refetchOnMount in that case, so explicitly revalidate it before display.
  const warm = query.isSuccess && !query.isFetchedAfterMount && query.fetchStatus === 'idle'
  const { refetch } = query
  useEffect(() => {
    if (changed) void client.resetQueries({ queryKey, exact: true })
    else if (warm) void refetch({ cancelRefetch: false })
  }, [changed, warm, refetch, client, queryKey])
  const pages = query.isSuccess && query.isFetchedAfterMount && !query.isStale ? query.data.pages : undefined
  return {
    report: pages?.[0],
    rows: pages?.flatMap((page) => page.rows) ?? [],
    error: changed ? null : query.error,
    refresh: () => void client.resetQueries({ queryKey, exact: true }),
    more: query.hasNextPage ? () => void query.fetchNextPage({ cancelRefetch: false }) : undefined,
    fetching: query.isFetching,
  }
}
