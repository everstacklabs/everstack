import { useQuery, useInfiniteQuery, type UseQueryResult } from '@tanstack/react-query'
import { listTraceSessions, getTraceSession } from '@/server/observability'
import type { GetTraceSessionResponse } from '@everstack/proto/everstack/traces/v1/observability_pb'

const TRACE_SESSIONS_KEY = ['trace-sessions']

export function useTraceSessions(pageSize = 50) {
    const query = useInfiniteQuery({
        queryKey: [...TRACE_SESSIONS_KEY, pageSize],
        initialPageParam: 0,
        queryFn: ({ pageParam }) => listTraceSessions({ limit: pageSize, offset: pageParam }),
        getNextPageParam: (lastPage, _pages, lastOffset) => {
            const nextOffset = lastOffset + lastPage.sessions.length
            return lastPage.sessions.length > 0 && nextOffset < lastPage.totalCount
                ? nextOffset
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
