import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useTraceUsers } from '@/hooks/observability/use-users'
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

export const Route = createFileRoute('/observability/users')({
    component: UsersPage,
})

function tsToDate(ts: ProtoTimestamp | undefined): Date | null {
    if (!ts) return null
    if (typeof (ts as any).toDate === 'function') return (ts as any).toDate()
    const seconds = typeof ts.seconds === 'bigint' ? Number(ts.seconds) : Number(ts.seconds ?? 0)
    return new Date(seconds * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000))
}

function UsersPage() {
    const navigate = useNavigate()
    const { data, isLoading } = useTraceUsers()

    const users = data?.users ?? []

    return (
        <div className="flex flex-col h-full w-full overflow-hidden">
            {users.length === 0 && !isLoading ? (
                <div className="flex flex-col flex-1 items-center justify-center text-white/70 gap-4">
                    <div className="text-center flex flex-col justify-center items-center space-y-2">
                        <span className="bg-brand-secondary-200 rounded-md p-2 inline-block mb-4">
                            <Iconify.Icon icon="heroicons:users" className="size-10 text-brand-secondary-700" />
                        </span>
                        <h3 className="text-lg font-medium text-white">No users found</h3>
                        <p className="text-sm w-2/3 mb-4 text-center text-white/60">
                            Users are created automatically when traces include a user_id. Start sending traces with user IDs to track per-user usage.
                        </p>
                    </div>
                </div>
            ) : (
                <div className="flex-1 min-h-0 overflow-y-auto">
                    <Table>
                        <TableHeader>
                            <TableRow className="border-brand-main-800/40">
                                <TableHead className="text-white/60">User ID</TableHead>
                                <TableHead className="text-white/60">Sessions</TableHead>
                                <TableHead className="text-white/60">Traces</TableHead>
                                <TableHead className="text-white/60">Total Tokens</TableHead>
                                <TableHead className="text-white/60">Cost</TableHead>
                                <TableHead className="text-white/60">Error Rate</TableHead>
                                <TableHead className="text-white/60">Last Seen</TableHead>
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
                                users.map((user) => (
                                    <TableRow
                                        key={user.userId}
                                        className="border-brand-main-800/40 cursor-pointer hover:bg-brand-main-900/20"
                                        onClick={() => navigate({ to: '/observability/users/$userId', params: { userId: user.userId } })}
                                    >
                                        <TableCell className="text-white font-medium">
                                            {user.userId.length > 24 ? `${user.userId.substring(0, 24)}...` : user.userId}
                                        </TableCell>
                                        <TableCell className="text-white/60">{user.sessionCount}</TableCell>
                                        <TableCell className="text-white/60">{user.traceCount}</TableCell>
                                        <TableCell className="text-white/60">{Number(user.totalTokens).toLocaleString()}</TableCell>
                                        <TableCell className="text-white/60">${user.totalCost?.toFixed(4)}</TableCell>
                                        <TableCell className={user.errorRate > 0.05 ? 'text-red-400' : 'text-white/60'}>
                                            {(user.errorRate * 100).toFixed(1)}%
                                        </TableCell>
                                        <TableCell className="text-white/60">
                                            {tsToDate(user.lastSeen)?.toLocaleString() ?? '-'}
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
