import { useQuery, useInfiniteQuery, type UseQueryResult } from '@tanstack/react-query'
import { listTraceSessions, getTraceSession } from '@/server/observability'
import type { GetTraceSessionResponse } from '@everstack/proto/everstack/traces/v1/observability_pb'

const TRACE_SESSIONS_KEY = ['trace-sessions']

type SessionsPageParam = { offset: number; startTime?: Date; endTime?: Date }

export function useTraceSessions(pageSize = 50) {
    const query = useInfiniteQuery({
        queryKey: [...TRACE_SESSIONS_KEY, pageSize],
        initialPageParam: { offset: 0 } as SessionsPageParam,
        queryFn: async ({ pageParam }) => {
            // Freeze the default 24-hour window on page one. Refetching page
            // one starts a fresh window, which every following page inherits.
            const endTime = pageParam.endTime ?? new Date()
            const startTime = pageParam.startTime ?? new Date(endTime.getTime() - 24 * 60 * 60 * 1000)
            const page = await listTraceSessions({ limit: pageSize, offset: pageParam.offset, startTime, endTime })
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
