import { Search as SearchIcon, MessagesSquare } from 'lucide-react'
import { RelativeTime } from '@everstack/admin-core'
import { formatTracePrice, sessionTokenCount } from '@/utils/trace-price'
import { ListError } from '@/components/layout/shell/list-error'
import { useMemo } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useTraceSessions } from '@/hooks/observability/use-sessions'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import {
    IDENTITY_LIST_MEMORY_KEYS,
    IdentityListToolbar,
    identityListSearchSchema,
    type IdentityListSearch,
} from '@/components/observability/identity-list-toolbar'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const { Badge } = ui

export const Route = createFileRoute('/observability/sessions')({
    component: SessionsPage,
    validateSearch: identityListSearchSchema,
    beforeLoad: restorePageMemory('sessions', IDENTITY_LIST_MEMORY_KEYS, (s) => identityListSearchSchema.safeParse(s).success),
})


function formatDuration(ns: number): string {
    const ms = ns / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
    return `${(ms / 60_000).toFixed(1)}m`
}

function SessionsPage() {
    const navigate = useNavigate()
    const search = Route.useSearch()
    const navigateHere = Route.useNavigate()
    useRememberPage('sessions', search, IDENTITY_LIST_MEMORY_KEYS)
    const { sessions, totalCount, isLoading, error, fetchNextPage, hasNextPage, isFetchingNextPage, refetch, dataUpdatedAt, isFetching } =
        useTraceSessions(50, { search: search.q, range: search.range, from: search.from, to: search.to })
    const update = (patch: Partial<IdentityListSearch>) =>
        navigateHere({ search: (prev) => ({ ...prev, ...patch }), replace: true })

    const columns: ColumnConfig<any>[] = useMemo(() => [
        {
            id: 'sessionId',
            header: 'Session ID',
            width: 200,
            minWidth: 140,
            render: (s: any) => (
                <span className="truncate font-mono text-sm font-medium text-brand-main-50">
                    {s.sessionId?.length > 20 ? `${s.sessionId.substring(0, 20)}...` : s.sessionId}
                </span>
            ),
        },
        {
            id: 'kind',
            header: 'Kind',
            width: 120,
            minWidth: 100,
            render: (s: any) => {
                const kinds: string[] = s.kinds ?? []
                if (kinds.length === 0) {
                    return <span className="text-xs text-brand-main-400">-</span>
                }
                return (
                    <div className="flex items-center gap-1 flex-wrap">
                        {kinds.map((k) => (
                            <Badge
                                key={k}
                                variant="outline"
                                className="py-0.5 text-xs capitalize text-brand-main-200"
                            >
                                {k}
                            </Badge>
                        ))}
                    </div>
                )
            },
        },
        {
            id: 'userId',
            header: 'User',
            width: 160,
            minWidth: 100,
            render: (s: any) => (
                <span className="truncate font-mono text-xs text-brand-main-100">{s.userId || '-'}</span>
            ),
        },
        {
            id: 'traceCount',
            header: 'Traces',
            width: 80,
            minWidth: 60,
            render: (s: any) => (
                <span className="text-xs tabular-nums text-brand-main-100">{s.traceCount}</span>
            ),
        },
        {
            id: 'duration',
            header: 'Duration',
            width: 100,
            minWidth: 80,
            render: (s: any) => (
                <span className="text-xs tabular-nums text-brand-main-100">{formatDuration(Number(s.totalDurationNs))}</span>
            ),
        },
        {
            id: 'tokens',
            header: 'Tokens',
            width: 100,
            minWidth: 80,
            render: (s: any) => (
                <span className="text-xs tabular-nums text-brand-main-100">
                    {sessionTokenCount(s).toLocaleString()}
                </span>
            ),
        },
        {
            id: 'cost',
            header: 'Estimated cost',
            width: 154,
            minWidth: 122,
            render: (s: any) => (
                <span className="font-mono text-xs tabular-nums text-brand-main-100">{formatTracePrice(s)}</span>
            ),
        },
        {
            id: 'errors',
            header: 'Errors',
            width: 80,
            minWidth: 60,
            render: (s: any) => (
                <span className={`text-xs ${s.errorCount > 0 ? 'text-danger' : 'text-brand-main-400'}`}>
                    {s.errorCount ?? 0}
                </span>
            ),
        },
        {
            id: 'environment',
            header: 'Env',
            width: 110,
            minWidth: 80,
            render: (s: any) => (
                <span className="text-xs tabular-nums text-brand-main-100">{s.environment || '-'}</span>
            ),
        },
        {
            id: 'lastActive',
            header: 'Last active',
            width: 140,
            minWidth: 128,
            render: (s: any) => (
                <span className="truncate text-xs text-brand-main-100">
                    <RelativeTime value={s.lastTraceAt} />
                </span>
            ),
        },
    ], [])

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            <IdentityListToolbar
                search={search}
                onChange={update}
                count={isLoading ? undefined : `${sessions.length.toLocaleString()} of ${totalCount.toLocaleString()} sessions`}
                searchLabel="Search sessions"
                searchPlaceholder="Search session IDs"
                canSearch={totalCount > 0}
                updatedAt={dataUpdatedAt || undefined}
                isFetching={isFetching && !isLoading && !isFetchingNextPage}
                onRefresh={() => void refetch()}
            />
            {isLoading ? (
                <SkelRows count={8} label="Loading sessions" lead="none" lines={1} meta trail="text" flush className="es-rule-b" />
            ) : error && sessions.length === 0 ? (
                <ListError title="Couldn't load sessions" error={error} onRetry={refetch} />
            ) : sessions.length === 0 && search.q ? (
                <ListEmpty
                    icon={SearchIcon}
                    title="No sessions match"
                    action={<Button variant="outline" onClick={() => update({ q: undefined })}>Clear search</Button>}
                >
                    No session ID in this window contains your search.
                </ListEmpty>
            ) : sessions.length === 0 ? (
                <ListEmpty icon={MessagesSquare} title="No sessions in this window">
                    Sessions appear when traces carry a session_id. Send traces with session IDs to see them here, or
                    widen the window.
                </ListEmpty>
            ) : (
                <ResponsiveTable
                    enableVirtualization
                    onScrollNearEnd={hasNextPage && !isFetchingNextPage ? () => { void fetchNextPage() } : undefined}
                    isLoadingMore={isFetchingNextPage}
                    columns={columns}
                    data={sessions}
                    enableResizing={true}
                    minTableWidth="100%"
                    emptyMessage="No sessions found."
                    onRowClick={(s: any) => navigate({ to: '/observability/sessions/$sessionId', params: { sessionId: s.sessionId } })}
                    rowKey={(s: any) => s.sessionId}
                />
            )}
        </div>
    )
}
