import { useEffect, useState } from 'react'
import { Icon } from '@iconify/react'
import { useExecutionStore, type ExecutionEvent } from '@/stores/execution-store'
import { useStudioStore } from '@/stores/studio-store'
import { getWorkflowExecution } from '@/server/workflow-executions'
import { ExecutionTimeline } from './execution-timeline'
import { NodeExecutionDetails } from './node-execution-details'
import type { WorkflowExecution } from '@/server/workflow-executions'
import { ui } from '@everstack/ui'

const { Button } = ui

function formatTimestamp(unixMs: bigint | number): string {
    const ms = typeof unixMs === 'bigint' ? Number(unixMs) : unixMs
    if (!ms) return '-'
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

const statusConfig: Record<string, { label: string; color: string; bg: string }> = {
    running: { label: 'Running', color: 'text-blue-400 light:text-blue-600', bg: 'bg-blue-500/20' },
    completed: { label: 'Completed', color: 'text-emerald-400 light:text-emerald-600', bg: 'bg-emerald-500/20' },
    failed: { label: 'Failed', color: 'text-red-400 light:text-red-600', bg: 'bg-red-500/20' },
}

export function ExecutionDetail() {
    const selectedExecutionId = useExecutionStore((s) => s.selectedExecutionId)
    const clearSelectedExecution = useExecutionStore((s) => s.clearSelectedExecution)
    const tenantId = useStudioStore((s) => s.tenantId)

    const [execution, setExecution] = useState<WorkflowExecution | null>(null)
    const [loading, setLoading] = useState(true)
    const [error, setError] = useState<string | null>(null)
    const [staticEvents, setStaticEvents] = useState<ExecutionEvent[]>([])
    const [replaying, setReplaying] = useState(false)

    useEffect(() => {
        if (!selectedExecutionId || !tenantId) return

        setLoading(true)
        setError(null)

        getWorkflowExecution(selectedExecutionId, tenantId)
            .then((res) => {
                const exec = res.execution
                if (exec) {
                    setExecution(exec)

                    // Parse events JSON for timeline
                    if (exec.eventsJson) {
                        try {
                            const raw = JSON.parse(exec.eventsJson) as Array<{
                                type: string
                                node_id: string
                                node_type: string
                                node_label: string
                                data?: Record<string, string>
                                chunk_content?: string
                                error?: string
                                timestamp: number
                                duration_ms?: number
                            }>
                            const parsed: ExecutionEvent[] = raw.map((e) => ({
                                type: e.type as ExecutionEvent['type'],
                                nodeId: e.node_id,
                                nodeType: e.node_type,
                                nodeLabel: e.node_label,
                                data: e.data,
                                chunkContent: e.chunk_content,
                                error: e.error,
                                timestamp: e.timestamp,
                                durationMs: e.duration_ms,
                            }))
                            setStaticEvents(parsed)
                        } catch {
                            setStaticEvents([])
                        }
                    }
                }
            })
            .catch((err) => {
                setError(err instanceof Error ? err.message : String(err))
            })
            .finally(() => {
                setLoading(false)
            })
    }, [selectedExecutionId, tenantId])

    const handleReplay = () => {
        if (!execution || replaying) return

        const workflowId = execution.workflowId
        if (!workflowId || !tenantId) return

        setReplaying(true)

        // Reconstruct input messages from the execution
        const messages = execution.inputMessages.map((m) => ({
            role: m.role,
            content: m.content,
        }))

        const metadata: Record<string, string> = {}
        for (const [k, v] of Object.entries(execution.requestMetadata)) {
            metadata[k] = v
        }

        // Cancel any existing execution first
        const prevCtrl = useExecutionStore.getState().abortController
        if (prevCtrl) prevCtrl.abort()

        // Clear selected execution and switch to chat tab
        useExecutionStore.getState().clearSelectedExecution()

        // Set metadata from the original execution so sendMessage picks it up
        useExecutionStore.setState({ metadata })

        // Use the store's sendMessage which handles the full lifecycle properly.
        // Send the last user message content — sendMessage will prepend it to
        // the existing messages array. We seed the messages with the original
        // conversation history minus the last user message.
        const userMessages = messages.filter((m) => m.role === 'user')
        const lastUserContent = userMessages.length > 0
            ? userMessages[userMessages.length - 1].content
            : messages[messages.length - 1]?.content ?? ''

        // Seed the conversation history (everything except the last user message)
        const seedMessages = messages.slice(0, -1).map((m) => ({
            role: m.role as 'user' | 'assistant',
            content: m.content,
        }))

        useExecutionStore.setState({
            messages: seedMessages,
            activeTab: 'chat',
        })

        useExecutionStore.getState().sendMessage(lastUserContent)
    }

    if (loading) {
        return (
            <div className="flex flex-col items-center justify-center py-12 text-brand-main-400">
                <Icon icon="lucide:loader-2" className="h-8 w-8 animate-spin mb-2 opacity-50" />
                <span className="text-sm">Loading execution...</span>
            </div>
        )
    }

    if (error) {
        return (
            <div className="p-4">
                <button
                    onClick={clearSelectedExecution}
                    className="flex items-center gap-1 text-xs text-brand-main-400 hover:text-white light:hover:text-brand-main-50 transition-colors mb-3"
                >
                    <Icon icon="lucide:arrow-left" className="h-3 w-3" />
                    Back
                </button>
                <div className="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-sm text-red-400 light:text-red-600">
                    {error}
                </div>
            </div>
        )
    }

    if (!execution) return null

    const status = statusConfig[execution.status] ?? statusConfig.running

}
