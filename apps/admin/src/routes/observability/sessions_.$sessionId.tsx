import { TriangleAlert, SearchX } from 'lucide-react'
import { formatTracePrice, sessionTokenCount } from '@/utils/trace-price'
import { createFileRoute, Link } from '@tanstack/react-router'
import { useTraceSession } from '@/hooks/observability/use-sessions'
import { SkelLine } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { DetailHeading, QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { LinkedTracesTable } from '@/components/observability/linked-traces-table'
import { DetailSection, FigureStrip } from '@/components/observability/detail-parts'
import { SettingsCard, SettingsRow } from '@/components/deployments/sandbox/settings-rows'

export const Route = createFileRoute('/observability/sessions_/$sessionId')({
    component: SessionDetailPage,
})

function formatDuration(ns: number): string {
    const ms = ns / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`
    return `${(ms / 60_000).toFixed(1)}m`
}

function SessionDetailPage() {
    const { sessionId } = Route.useParams()
    const { data, isLoading, error } = useTraceSession(sessionId)
    const userId = data?.session?.userId
    const header = (
        <PageToolbar>
            <DetailHeading
                backTo="/observability/sessions"
                backLabel="Sessions"
                title={sessionId}
                mono
                meta={userId ? `User ${userId}` : undefined}
            />
            {userId && (
                <Link to="/observability/users/$userId" params={{ userId }} className={`${QUIET_BUTTON} ml-auto`}>
                    Open user
                </Link>
            )}
        </PageToolbar>
    )

    const session = data?.session

    if (!isLoading && !session) {
        return (
            <div className="flex h-full w-full flex-col">
                {header}
                {error ? (
                    <ListEmpty icon={TriangleAlert} title="Could not load this session">
                        {(error as Error).message}
                    </ListEmpty>
                ) : (
                    <ListEmpty icon={SearchX} title="Session not found">
                        No session with this ID in the stored traces.
                    </ListEmpty>
                )}
            </div>
        )
    }

    const totalTokens = sessionTokenCount(session)
    const errorCount = session?.errorCount ?? 0

    return (
        <div className="flex h-full w-full flex-col overflow-hidden">
            {header}

            <div className="min-h-0 flex-1 overflow-y-auto">
                <div className="space-y-7 p-4 pb-10 md:p-6">
                    <FigureStrip
                        label="Session figures"
                        loading={isLoading}
                        figures={[
                            { label: 'Traces', value: (session?.traceCount ?? 0).toLocaleString() },
                            { label: 'Duration', value: formatDuration(Number(session?.totalDurationNs ?? 0)) },
                            { label: 'Total tokens', value: totalTokens.toLocaleString() },
                            { label: 'Estimated cost', value: formatTracePrice(session) },
                            { label: 'Errors', value: errorCount.toLocaleString(), tone: errorCount > 0 ? 'danger' : undefined },
                        ]}
                    />

                    <SettingsCard id="session-details" title="Details">
                        <SettingsRow label="Models">
                            {isLoading ? <SkelLine className="w-32" /> : (
                                <span className="text-[13px] text-brand-main-100">{session?.models?.join(', ') || 'None recorded'}</span>
                            )}
                        </SettingsRow>
                        <SettingsRow label="Environment">
                            {isLoading ? <SkelLine className="w-20" /> : (
                                <span className="text-[13px] text-brand-main-100">{session?.environment || 'None recorded'}</span>
                            )}
                        </SettingsRow>
                    </SettingsCard>

                    <DetailSection id="session-traces" title="Traces in this session">
                        <LinkedTracesTable sessionId={sessionId} />
                    </DetailSection>
                </div>
            </div>
        </div>
    )
}
