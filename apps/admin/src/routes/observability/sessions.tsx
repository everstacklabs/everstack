import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useTraceSessions } from '@/hooks/observability/use-sessions'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
type ProtoTimestamp = { seconds?: bigint | number; nanos?: number; toDate?: () => Date }

const {
    Table,
    TableBody,
    TableCell,
    TableHead,
    TableHeader,
    TableRow,
} = ui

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

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            {sessions.length === 0 && !isLoading ? (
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
                <div className="flex-1 min-h-0 overflow-y-auto">
                    <Table>
                        <TableHeader>
                            <TableRow className="border-brand-main-800/40">
                                <TableHead className="text-white/60">Session ID</TableHead>
                                <TableHead className="text-white/60">User ID</TableHead>
                                <TableHead className="text-white/60">Traces</TableHead>
                                <TableHead className="text-white/60">Duration</TableHead>
                                <TableHead className="text-white/60">Tokens</TableHead>
                                <TableHead className="text-white/60">Cost</TableHead>
                                <TableHead className="text-white/60">Last Active</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {isLoading ? (
                                Array.from({ length: 5 }).map((_, i) => (
                                    <TableRow key={i} className="border-brand-main-800/40">
                                        {Array.from({ length: 7 }).map((_, j) => (
                                            <TableCell key={j}>
                                                <div className="h-4 w-20 bg-brand-main-900/60 rounded animate-pulse" />
                                            </TableCell>
                                        ))}
                                    </TableRow>
                                ))
                            ) : (
                                sessions.map((session) => (
                                    <TableRow
                                        key={session.sessionId}
                                        className="border-brand-main-800/40 cursor-pointer hover:bg-brand-main-900/20"
                                        onClick={() => navigate({ to: '/observability/sessions/$sessionId', params: { sessionId: session.sessionId } })}
                                    >
                                        <TableCell className="text-white font-mono text-sm">
                                            {session.sessionId.length > 20 ? `${session.sessionId.substring(0, 20)}...` : session.sessionId}
                                        </TableCell>
                                        <TableCell className="text-white/60">{session.userId || '-'}</TableCell>
                                        <TableCell className="text-white/60">{session.traceCount}</TableCell>
                                        <TableCell className="text-white/60">{formatDuration(Number(session.totalDurationNs))}</TableCell>
                                        <TableCell className="text-white/60">
                                            {(Number(session.totalInputTokens) + Number(session.totalOutputTokens)).toLocaleString()}
                                        </TableCell>
                                        <TableCell className="text-white/60">
                                            ${session.totalCost?.toFixed(4) ?? '0.0000'}
                                        </TableCell>
                                        <TableCell className="text-white/60">
                                            {tsToDate(session.lastTraceAt)?.toLocaleString() ?? '-'}
                                        </TableCell>
                                    </TableRow>
                                ))
                            )}
                        </TableBody>
                    </Table>
                </div>
            )}
        </div>
    )
}
