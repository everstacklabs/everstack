import { ListEmpty } from '@/components/layout/shell/list-empty'
import { History } from 'lucide-react'
import { useEffect } from 'react'
import { Icon } from '@iconify/react'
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

const statusConfig: Record<string, { icon: string; color: string; bg: string }> = {
    running: { icon: 'lucide:loader-2', color: 'text-info', bg: 'bg-info-surface-strong' },
    completed: { icon: 'lucide:check', color: 'text-success', bg: 'bg-success-surface-strong' },
    failed: { icon: 'lucide:x', color: 'text-danger', bg: 'bg-danger-surface-strong' },
}

const triggerIcons: Record<string, string> = {
    manual: 'lucide:play',
    webhook: 'lucide:webhook',
    schedule: 'lucide:clock',
    replay: 'lucide:refresh-cw',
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
                <Icon icon="lucide:loader-2" className="h-8 w-8 animate-spin mb-2 opacity-50" />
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

}
