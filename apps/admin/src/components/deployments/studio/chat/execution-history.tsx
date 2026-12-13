import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useEffect } from 'react'
import { Check, ChevronRight, Clock, History, LoaderCircle, Play, RefreshCw, Webhook, X, type LucideIcon } from 'lucide-react'
import { useExecutionStore } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { ui } from '@everstack/ui'

const { Button } = ui

function formatTimestamp(unixMs: bigint | number): string {
    const ms = typeof unixMs === 'bigint' ? Number(unixMs) : unixMs
    if (!ms) return ''
    const date = new Date(ms)
    return date.toLocaleString(undefined, {
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
    })
}

function formatDuration(ms: number): string {
    if (!ms) return '-'
    if (ms < 1000) return `${ms}ms`
    return `${(ms / 1000).toFixed(1)}s`
}

const statusConfig: Record<string, { icon: LucideIcon; color: string; bg: string }> = {
    running: { icon: LoaderCircle, color: 'text-info', bg: 'bg-info-surface-strong' },
    completed: { icon: Check, color: 'text-success', bg: 'bg-success-surface-strong' },
    failed: { icon: X, color: 'text-danger', bg: 'bg-danger-surface-strong' },
}

const triggerIcons: Record<string, LucideIcon> = {
    manual: Play,
    webhook: Webhook,
    schedule: Clock,
    replay: RefreshCw,
}

export function ExecutionHistory() {
    const executions = useExecutionStore((s) => s.executions)
    const executionsTotal = useExecutionStore((s) => s.executionsTotal)
    const loadingExecutions = useExecutionStore((s) => s.loadingExecutions)
    const fetchExecutions = useExecutionStore((s) => s.fetchExecutions)
    const selectExecution = useExecutionStore((s) => s.selectExecution)

    const workflowId = useStudioStore((s) => s.workflowId)
    const tenantId = useStudioStore((s) => s.tenantId)

    useEffect(() => {
        if (workflowId && tenantId) {
            fetchExecutions(workflowId, tenantId)
        }
    }, [workflowId, tenantId, fetchExecutions])

    const handleLoadMore = () => {
        if (workflowId && tenantId) {
            fetchExecutions(workflowId, tenantId, { offset: executions.length })
        }
    }

    if (loadingExecutions && executions.length === 0) {
        return (
            <div className="flex flex-col items-center justify-center py-12 text-brand-main-400">
                <LoaderCircle aria-hidden className="h-8 w-8 animate-spin mb-2 opacity-50" />
                <span className="text-sm">Loading executions...</span>
            </div>
        )
    }

    if (executions.length === 0) {
        return (
            <ListEmpty compact icon={History} title="No executions">
                Run this workflow to see its execution history.
            </ListEmpty>
        )
    }

    return (
        <div className="flex flex-col">
            {executions.map((exec) => {
                const status = statusConfig[exec.status] ?? statusConfig.running
                const TriggerIcon = triggerIcons[exec.triggerType] ?? Play

                return (
                    <button
                        key={exec.id}
                        onClick={() => selectExecution(exec.id)}
                        className="flex items-center gap-2.5 px-3 py-2.5 border-b border-brand-main-800 hover:bg-brand-main-800/50 transition-colors text-left w-full"
                    >
                        {/* Status badge */}
                        <div className={`flex-shrink-0 h-5 w-5 rounded-full ${status.bg} flex items-center justify-center`}>
                            <status.icon aria-hidden
                                className={`h-3 w-3 ${status.color} ${exec.status === 'running' ? 'animate-spin' : ''}`}
                            />
                        </div>

                        {/* Main info */}
                        <div className="flex-1 min-w-0">
                            <div className="flex items-center gap-1.5">
                                <TriggerIcon aria-hidden className="h-3 w-3 text-brand-main-400 flex-shrink-0" />
                                <span className="text-xs text-brand-main-200 truncate">
                                    {exec.triggerType}
                                </span>
                                {exec.resolvedModel && (
                                    <span className="text-[10px] text-brand-main-500 truncate">
                                        {exec.resolvedModel}
                                    </span>
                                )}
                            </div>
                            <div className="text-[10px] text-brand-main-500 mt-0.5">
                                {formatTimestamp(exec.startedAt)}
                            </div>
                        </div>

                        {/* Right side: duration & tokens */}
                        <div className="flex-shrink-0 text-right">
                            <div className="text-[10px] text-brand-main-400 tabular-nums">
                                {formatDuration(exec.durationMs)}
                            </div>
                            {exec.totalTokens > 0 && (
                                <div className="text-[10px] text-brand-main-500 tabular-nums">
                                    {exec.totalTokens} tok
                                </div>
                            )}
                        </div>

                        <ChevronRight aria-hidden className="h-3 w-3 text-brand-main-600 flex-shrink-0" />
                    </button>
                )
            })}

            {/* Load more */}
            {executions.length < executionsTotal && (
                <Button
                    variant="ghost"
                    size="sm"
                    onClick={handleLoadMore}
                    disabled={loadingExecutions}
                    className="h-9 text-xs"
                >
                    {loadingExecutions ? (
                        <span className="flex items-center justify-center gap-1.5">
                            <LoaderCircle aria-hidden className="h-3 w-3 animate-spin" />
                            Loading...
                        </span>
                    ) : (
                        `Load more (${executions.length} of ${executionsTotal})`
                    )}
                </Button>
            )}
        </div>
    )
}
