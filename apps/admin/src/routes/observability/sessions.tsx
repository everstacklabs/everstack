import { useMemo } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useTraceSessions } from '@/hooks/observability/use-sessions'
import { Iconify } from '@everstack/ui/icons'
import { Loader } from '@everstack/ui/components'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'

type ProtoTimestamp = { seconds?: bigint | number; nanos?: number; toDate?: () => Date }

export const Route = createFileRoute('/observability/sessions')({
    component: SessionsPage,
})

function tsToDate(ts: ProtoTimestamp | undefined): Date | null {
    if (!ts) return null
    if (typeof (ts as any).toDate === 'function') return (ts as any).toDate()
    const seconds = typeof ts.seconds === 'bigint' ? Number(ts.seconds) : Number(ts.seconds ?? 0)
    return new Date(seconds * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000))
}

function formatDuration(ns: number): string {
    const ms = ns / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
    return `${(ms / 60_000).toFixed(1)}m`
}

function SessionsPage() {
    const navigate = useNavigate()
    const { data, isLoading } = useTraceSessions()

    const sessions = data?.sessions ?? []

    const columns: ColumnConfig<any>[] = useMemo(() => [
        {
            id: 'sessionId',
            header: 'Session ID',
            width: 220,
            minWidth: 140,
            render: (s: any) => (
                <span className="truncate font-mono font-medium text-brand-secondary-100 text-xs">
                    {s.sessionId?.length > 20 ? `${s.sessionId.substring(0, 20)}...` : s.sessionId}
                </span>
            ),
        },
        {
            id: 'userId',
            header: 'User',
            width: 160,
            minWidth: 100,
            render: (s: any) => (
                <span className="truncate text-xs text-brand-main-100">{s.userId || '-'}</span>
            ),
        },
        {
            id: 'traceCount',
            header: 'Traces',
            width: 80,
            minWidth: 60,
            render: (s: any) => (
                <span className="text-xs text-brand-main-100">{s.traceCount}</span>
            ),
        },
        {
            id: 'duration',
            header: 'Duration',
            width: 100,
            minWidth: 80,
            render: (s: any) => (
                <span className="text-xs text-brand-main-100">{formatDuration(Number(s.totalDurationNs))}</span>
            ),
        },
        {
            id: 'tokens',
            header: 'Tokens',
            width: 100,
            minWidth: 80,
            render: (s: any) => (
                <span className="text-xs text-brand-main-100">
                    {(Number(s.totalInputTokens) + Number(s.totalOutputTokens)).toLocaleString()}
                </span>
            ),
        },
        {
            id: 'cost',
            header: 'Cost',
            width: 90,
            minWidth: 70,
            render: (s: any) => (
                <span className="text-xs text-brand-main-100">${s.totalCost?.toFixed(4) ?? '0.0000'}</span>
            ),
        },
        {
            id: 'lastActive',
            header: 'Last Active',
            width: 160,
            minWidth: 140,
            render: (s: any) => (
                <span className="truncate text-xs text-brand-main-100">
                    {tsToDate(s.lastTraceAt)?.toLocaleString() ?? '-'}
                </span>
            ),
        },
    ], [])

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            {isLoading ? (
                <div className="flex-1 flex items-center justify-center text-white/70">
                    <Loader loaderText="Loading sessions..." />
                </div>
            ) : sessions.length === 0 ? (
                <div className="flex flex-col flex-1 items-center justify-center text-white/70 gap-4">
                    <div className="text-center flex flex-col justify-center items-center space-y-2">
                        <span className="bg-brand-secondary-200 rounded-md p-2 inline-block mb-4">
                            <Iconify.Icon icon="heroicons:rectangle-stack" className="size-10 text-brand-secondary-700" />
                        </span>
                        <h3 className="text-lg font-medium text-white">No sessions found</h3>
                        <p className="text-sm w-2/3 mb-4 text-center text-white/60">
                            Sessions are created automatically when traces include a session_id. Start sending traces with session IDs to see them here.
                        </p>
                    </div>
                </div>
            ) : (
                <ResponsiveTable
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
