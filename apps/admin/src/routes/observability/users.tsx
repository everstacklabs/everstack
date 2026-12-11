import { useMemo } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useTraceUsers } from '@/hooks/observability/use-users'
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

type ProtoTimestamp = { seconds?: bigint | number; nanos?: number; toDate?: () => Date }

export const Route = createFileRoute('/observability/users')({
    component: UsersPage,
    validateSearch: identityListSearchSchema,
    beforeLoad: restorePageMemory('users', IDENTITY_LIST_MEMORY_KEYS, (s) => identityListSearchSchema.safeParse(s).success),
})

function tsToDate(ts: ProtoTimestamp | undefined): Date | null {
    if (!ts) return null
    if (typeof (ts as any).toDate === 'function') return (ts as any).toDate()
    const seconds = typeof ts.seconds === 'bigint' ? Number(ts.seconds) : Number(ts.seconds ?? 0)
    return new Date(seconds * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000))
}

function UsersPage() {
    const navigate = useNavigate()
    const search = Route.useSearch()
    const navigateHere = Route.useNavigate()
    useRememberPage('users', search, IDENTITY_LIST_MEMORY_KEYS)
    const { data, isLoading, error, refetch, dataUpdatedAt, isFetching } = useTraceUsers(50, 0, {
        search: search.q,
        range: search.range,
        from: search.from,
        to: search.to,
    })
    const update = (patch: Partial<IdentityListSearch>) =>
        navigateHere({ search: (prev) => ({ ...prev, ...patch }), replace: true })

    const users = data?.users ?? []

    const columns: ColumnConfig<any>[] = useMemo(() => [
        {
            id: 'userId',
            header: 'User ID',
            width: 220,
            minWidth: 140,
            render: (u: any) => (
                <span className="truncate font-mono text-xs font-medium text-brand-main-50">
                    {u.userId?.length > 24 ? `${u.userId.substring(0, 24)}...` : u.userId}
                </span>
            ),
        },
        {
            id: 'sessions',
            header: 'Sessions',
            width: 90,
            minWidth: 60,
            render: (u: any) => (
                <span className="text-xs text-brand-main-100">{u.sessionCount}</span>
            ),
        },
        {
            id: 'traces',
            header: 'Traces',
            width: 80,
            minWidth: 60,
            render: (u: any) => (
                <span className="text-xs text-brand-main-100">{u.traceCount}</span>
            ),
        },
        {
            id: 'tokens',
            header: 'Total tokens',
            width: 120,
            minWidth: 80,
            render: (u: any) => (
                <span className="text-xs text-brand-main-100">
                    {Number(u.totalTokens).toLocaleString()}
                </span>
            ),
        },
        {
            id: 'cost',
            header: 'Cost',
            width: 90,
            minWidth: 70,
            render: (u: any) => (
                <span className="text-xs text-brand-main-100">${u.totalCost?.toFixed(4) ?? '0.0000'}</span>
            ),
        },
        {
            id: 'errorRate',
            header: 'Error rate',
            width: 100,
            minWidth: 80,
            render: (u: any) => (
                <span className={`text-xs ${u.errorRate > 0.05 ? 'text-danger' : 'text-brand-main-100'}`}>
                    {(u.errorRate * 100).toFixed(1)}%
                </span>
            ),
        },
        {
            id: 'lastSeen',
            header: 'Last seen',
            width: 160,
            minWidth: 140,
            render: (u: any) => (
                <span className="truncate text-xs text-brand-main-100">
                    {tsToDate(u.lastSeen)?.toLocaleString() ?? '-'}
                </span>
            ),
        },
    ], [])

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            <IdentityListToolbar
                search={search}
                onChange={update}
                count={
                    isLoading
                        ? undefined
                        : `${users.length.toLocaleString()} of ${(data?.totalCount ?? users.length).toLocaleString()} users`
                }
                searchLabel="Search users"
                searchPlaceholder="Search user IDs"
                canSearch={users.length > 0}
                updatedAt={dataUpdatedAt || undefined}
                isFetching={isFetching && !isLoading}
                onRefresh={() => void refetch()}
            />
            {isLoading ? (
                <SkelRows count={8} label="Loading users" lead="none" lines={1} meta trail="text" flush className="es-rule-b" />
            ) : error && users.length === 0 ? (
                <ListEmpty icon="lucide:triangle-alert" title="Could not load users">
                    {(error as Error).message}
                </ListEmpty>
            ) : users.length === 0 && search.q ? (
                <ListEmpty
                    icon="lucide:search"
                    title="No users match"
                    action={<Button variant="outline" onClick={() => update({ q: undefined })}>Clear search</Button>}
                >
                    No user ID in this window contains your search.
                </ListEmpty>
            ) : users.length === 0 ? (
                <ListEmpty icon="lucide:users" title="No users in this window">
                    Users appear when traces carry a user_id. Send traces with user IDs to track usage per user, or widen
                    the window.
                </ListEmpty>
            ) : (
                <ResponsiveTable
                    columns={columns}
                    data={users}
                    enableResizing={true}
                    minTableWidth="100%"
                    emptyMessage="No users found."
                    onRowClick={(u: any) => navigate({ to: '/observability/users/$userId', params: { userId: u.userId } })}
                    rowKey={(u: any) => u.userId}
                />
            )}
        </div>
    )
}
