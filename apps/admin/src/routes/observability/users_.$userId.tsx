import { TriangleAlert, SearchX } from 'lucide-react'
import { formatTracePrice } from '@/utils/trace-price'
import { createFileRoute } from '@tanstack/react-router'
import { useTraceUser } from '@/hooks/observability/use-users'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading } from '@/components/layout/shell/toolbar-controls'
import { LinkedTracesTable } from '@/components/observability/linked-traces-table'
import { DetailSection, FigureStrip } from '@/components/observability/detail-parts'

type ProtoTimestamp = { seconds?: bigint | number; nanos?: number; toDate?: () => Date }

export const Route = createFileRoute('/observability/users_/$userId')({
    component: UserDetailPage,
})

function tsToDate(ts: ProtoTimestamp | undefined): Date | null {
    if (!ts) return null
    if (typeof ts.toDate === 'function') return ts.toDate()
    const seconds = typeof ts.seconds === 'bigint' ? Number(ts.seconds) : Number(ts.seconds ?? 0)
    return new Date(seconds * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000))
}

function UserDetailPage() {
    const { userId } = Route.useParams()
    const { data, isLoading, error } = useTraceUser(userId)
    const seen = data?.user
        ? `First seen ${tsToDate(data.user.firstSeen)?.toLocaleString() ?? '-'} · last seen ${tsToDate(data.user.lastSeen)?.toLocaleString() ?? '-'}`
        : undefined
    const header = (
        <PageToolbar>
            <DetailHeading backTo="/observability/users" backLabel="Users" title={userId} meta={seen} />
        </PageToolbar>
    )

    const user = data?.user

    if (!isLoading && !user) {
        return (
            <div className="flex h-full w-full flex-col">
                {header}
                {error ? (
                    <ListEmpty icon={TriangleAlert} title="Could not load this user">
                        {(error as Error).message}
                    </ListEmpty>
                ) : (
                    <ListEmpty icon={SearchX} title="User not found">
                        No user with this ID in the stored traces.
                    </ListEmpty>
                )}
            </div>
        )
    }

    const errorRate = user?.errorRate ?? 0

    return (
        <div className="flex h-full w-full flex-col overflow-hidden">
            {header}

            <div className="min-h-0 flex-1 overflow-y-auto">
                <div className="space-y-7 p-4 pb-10 md:p-6">
                    <FigureStrip
                        label="User figures"
                        loading={isLoading}
                        figures={[
                            { label: 'Sessions', value: (user?.sessionCount ?? 0).toLocaleString() },
                            { label: 'Traces', value: (user?.traceCount ?? 0).toLocaleString() },
                            { label: 'Total tokens', value: Number(user?.totalTokens ?? 0).toLocaleString() },
                            { label: 'Estimated cost', value: formatTracePrice(user) },
                            { label: 'Error rate', value: `${(errorRate * 100).toFixed(1)}%`, tone: errorRate > 0.05 ? 'danger' : undefined },
                        ]}
                    />

                    <DetailSection id="user-traces" title="Traces by this user">
                        <LinkedTracesTable userId={userId} />
                    </DetailSection>
                </div>
            </div>
        </div>
    )
}
