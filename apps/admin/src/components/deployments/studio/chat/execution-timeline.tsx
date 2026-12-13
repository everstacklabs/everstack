import { nodeTone } from '../canvas/node-appearance'
import { AgentCalls } from './agent-calls'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Activity, Check, Circle, X } from 'lucide-react'
import { useExecutionStore, type ExecutionEvent } from '@/stores/execution-store'
import { NODE_REGISTRY } from '../node-registry'
import type { StudioNodeType } from '../types'

interface ExecutionTimelineProps {
    staticEvents?: ExecutionEvent[]
}

export function ExecutionTimeline({ staticEvents }: ExecutionTimelineProps) {
    const liveEvents = useExecutionStore((s) => s.events)
    const activeNodeId = useExecutionStore((s) => s.activeNodeId)

    const events = staticEvents ?? liveEvents
    const isStatic = !!staticEvents

    // Group events by node (deduplicate, show latest status per node)
    const nodeEvents = getNodeEvents(events)

    if (nodeEvents.length === 0) {
        return (
            <ListEmpty compact icon={Activity} title="No execution events">
                Events appear here as the workflow runs.
            </ListEmpty>
        )
    }

    return (
        <div className="flex flex-col gap-1 py-2">
            {nodeEvents.map((nodeEvt, idx) => {
                const meta = NODE_REGISTRY[nodeEvt.nodeType as StudioNodeType]
                const NodeIcon = meta?.Icon ?? Circle
                const isActive = !isStatic && nodeEvt.nodeId === activeNodeId
                const isCompleted = nodeEvt.status === 'completed'
                const isError = nodeEvt.status === 'error'

                return (
                    <div key={`${nodeEvt.nodeId}-${idx}`}>
                        <div className="flex items-center gap-2 px-3 py-1.5">
                        {/* Status indicator */}
                        <div className="flex-shrink-0">
                            {isActive && (
                                <div className="h-5 w-5 rounded-full border-2 border-info-solid animate-pulse flex items-center justify-center">
                                    <div className="h-2 w-2 rounded-full bg-info-solid" />
                                </div>
                            )}
                            {isCompleted && (
                                <div className="h-5 w-5 rounded-full bg-success-surface-strong flex items-center justify-center">
                                    <Check aria-hidden className="h-3 w-3 text-success" />
                                </div>
                            )}
                            {isError && (
                                <div className="h-5 w-5 rounded-full bg-danger-surface-strong flex items-center justify-center">
                                    <X aria-hidden className="h-3 w-3 text-danger" />
                                </div>
                            )}
                            {!isActive && !isCompleted && !isError && (
                                <div className="h-5 w-5 rounded-full border border-brand-main-600 flex items-center justify-center">
                                    <div className="h-2 w-2 rounded-full bg-brand-main-500" />
                                </div>
                            )}
                        </div>

                        {/* Node icon + label */}
                        <div
                            className="flex h-5 w-5 items-center justify-center rounded flex-shrink-0"
                            style={{ color: meta ? nodeTone(meta.type) : 'var(--color-brand-main-300)', backgroundColor: 'var(--es-hover)' }}
                        >
                            <NodeIcon aria-hidden className="h-3 w-3" />
                        </div>

                        <span className="text-xs text-brand-main-200 truncate flex-1">
                            {nodeEvt.nodeLabel || nodeEvt.nodeType}
                        </span>

                        {/* Duration */}
                        {nodeEvt.durationMs !== undefined && nodeEvt.durationMs > 0 && (
                            <span className="text-[10px] text-brand-main-400 tabular-nums flex-shrink-0">
                                {nodeEvt.durationMs}ms
                            </span>
                        )}

                        {/* Error message */}
                        {isError && nodeEvt.error && (
                            <span className="text-[10px] text-danger truncate max-w-[120px]">
                                {nodeEvt.error}
                            </span>
                        )}
                        </div>
                        {nodeEvt.nodeType === 'agent' && <AgentCalls events={events} nodeId={nodeEvt.nodeId} historical={isStatic} />}
                    </div>
                )
            })}
        </div>
    )
}

interface NodeEventSummary {
    nodeId: string
    nodeType: string
    nodeLabel: string
    status: 'started' | 'completed' | 'error'
    durationMs?: number
    error?: string
}

function getNodeEvents(events: ExecutionEvent[]): NodeEventSummary[] {
    const nodeMap = new Map<string, NodeEventSummary>()
    const order: string[] = []

    for (const evt of events) {
        if (!evt.type.startsWith('node.')) continue
        if (!evt.nodeId) continue

        if (!nodeMap.has(evt.nodeId)) {
            order.push(evt.nodeId)
        }

        const status = evt.type === 'node.started'
            ? 'started'
            : evt.type === 'node.completed'
                ? 'completed'
                : evt.type === 'node.error'
                    ? 'error'
                    : 'started'

        nodeMap.set(evt.nodeId, {
            nodeId: evt.nodeId,
            nodeType: evt.nodeType,
            nodeLabel: evt.nodeLabel,
            status,
            durationMs: evt.durationMs,
            error: evt.error,
        })
    }

    return order.map((id) => nodeMap.get(id)!).filter(Boolean)
}
