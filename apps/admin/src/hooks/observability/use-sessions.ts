import { useQuery, useInfiniteQuery, type UseQueryResult } from '@tanstack/react-query'
import { listTraceSessions, getTraceSession } from '@/server/observability'
import type { GetTraceSessionResponse } from '@everstack/proto/everstack/traces/v1/observability_pb'
import { resolveWindow, type RangeKey } from '@/components/observability/metrics/time-window'

const TRACE_SESSIONS_KEY = ['trace-sessions']

type SessionsPageParam = { offset: number; startTime?: Date; endTime?: Date }

/**
 * What an identity list (sessions, users) is narrowed to: an id search and
 * the activity window. The server matches the search against the id only.
 */
export type IdentityListScope = { search?: string; range?: RangeKey; from?: string; to?: string }

/** The window an identity list reads, resolved against the clock now. */
export function identityWindow(scope: IdentityListScope): { startTime: Date; endTime: Date } {
    const w = resolveWindow(scope.range ?? '24h', scope.from, scope.to, Date.now())
    return { startTime: new Date(w.start), endTime: new Date(w.end) }
}

export function useTraceSessions(pageSize = 50, scope: IdentityListScope = {}) {
    const query = useInfiniteQuery({
        queryKey: [...TRACE_SESSIONS_KEY, pageSize, scope.search ?? '', scope.range ?? '24h', scope.from ?? '', scope.to ?? ''],
        initialPageParam: { offset: 0 } as SessionsPageParam,
        queryFn: async ({ pageParam }) => {
            // Freeze the window on page one. Refetching page one starts a
            // fresh window, which every following page inherits.
            const fresh = pageParam.startTime && pageParam.endTime ? null : identityWindow(scope)
            const endTime = pageParam.endTime ?? fresh!.endTime
            const startTime = pageParam.startTime ?? fresh!.startTime
            const page = await listTraceSessions({
                limit: pageSize,
                offset: pageParam.offset,
                startTime,
                endTime,
                search: scope.search || undefined,
            })
            return { ...page, startTime, endTime }
        },
        getNextPageParam: (lastPage, _pages, lastParam): SessionsPageParam | undefined => {
            const nextOffset = lastParam.offset + lastPage.sessions.length
            return lastPage.sessions.length > 0 && nextOffset < lastPage.totalCount
                ? { offset: nextOffset, startTime: lastPage.startTime, endTime: lastPage.endTime }
                : undefined
        },
        refetchOnWindowFocus: false,
        staleTime: 30_000,
    })
    return {
        ...query,
        sessions: query.data?.pages.flatMap((page) => page.sessions) ?? [],
        totalCount: query.data?.pages[0]?.totalCount ?? 0,
    }
}

export function useTraceSession(sessionId: string): UseQueryResult<GetTraceSessionResponse, Error> {
    return useQuery({
        queryKey: [...TRACE_SESSIONS_KEY, 'detail', sessionId],
        queryFn: () => getTraceSession(sessionId),
        enabled: !!sessionId,
        refetchOnWindowFocus: false,
        staleTime: 30_000,
    })
}
