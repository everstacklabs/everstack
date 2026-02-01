import { Icon } from '@iconify/react'
import { useExecutionStore, type ExecutionEvent } from '@/stores/execution-store'
import { NODE_REGISTRY } from '../node-registry'
import type { StudioNodeType } from '../types'

interface NodeExecutionDetailsProps {
    staticEvents?: ExecutionEvent[]
}

const VALUE_STYLE_MAP: Record<string, { color: string; bg: string }> = {
    pass: { color: 'text-emerald-400', bg: 'bg-emerald-500/20' },
    block: { color: 'text-red-400', bg: 'bg-red-500/20' },
    hit: { color: 'text-emerald-400', bg: 'bg-emerald-500/20' },
    miss: { color: 'text-amber-400', bg: 'bg-amber-500/20' },
    true: { color: 'text-emerald-400', bg: 'bg-emerald-500/20' },
    false: { color: 'text-red-400', bg: 'bg-red-500/20' },
}

function formatNumber(value: string): string {
    const num = parseInt(value, 10)
    if (isNaN(num)) return value
    return num.toLocaleString()
}

function isTokenField(key: string): boolean {
    return key.endsWith('_tokens') || key === 'total_tokens' || key === 'prompt_tokens' || key === 'completion_tokens'
}

function isPreviewField(key: string): boolean {
    return key.endsWith('_preview')
}

function isBooleanField(value: string): boolean {
    return value === 'true' || value === 'false'
}

function renderValue(key: string, value: string) {
    // Styled pills for pass/block, hit/miss, true/false
    const style = VALUE_STYLE_MAP[value]
    if (style) {
        return (
            <span className={`inline-flex items-center rounded-full px-1.5 py-0.5 text-[10px] font-medium ${style.bg} ${style.color}`}>
                {value}
            </span>
        )
    }

    // Boolean badges
    if (isBooleanField(value)) {
        const isTrue = value === 'true'
        return (
            <span className={`inline-flex items-center rounded-full px-1.5 py-0.5 text-[10px] font-medium ${isTrue ? 'bg-emerald-500/20 text-emerald-400' : 'bg-red-500/20 text-red-400'}`}>
                {value}
            </span>
        )
    }

    // Token counts with comma formatting
    if (isTokenField(key)) {
        return <span className="text-brand-main-200 font-mono text-[10px]">{formatNumber(value)}</span>
    }

    // Preview fields in monospace
    if (isPreviewField(key)) {
        return (
            <span className="text-brand-main-300 font-mono text-[10px] break-all line-clamp-3">
                {value}
            </span>
        )
    }

    return <span className="text-brand-main-200 text-[11px]">{value}</span>
}

function formatFieldLabel(key: string): string {
    return key
        .replace(/_/g, ' ')
        .replace(/\b\w/g, (c) => c.toUpperCase())
}

export function NodeExecutionDetails({ staticEvents }: NodeExecutionDetailsProps) {
    const liveEvents = useExecutionStore((s) => s.events)
    const events = staticEvents ?? liveEvents

    const completedNodes = events.filter(
        (e) => e.type === 'node.completed' || e.type === 'node.error'
    )

    if (completedNodes.length === 0) {
        return (
            <div className="flex flex-col items-center justify-center py-12 text-brand-main-400">
                <Icon icon="lucide:layers" className="h-10 w-10 mb-3 opacity-40" />
                <p className="text-sm">No node execution data yet</p>
                <p className="text-xs mt-1 opacity-60">Execute a workflow to see per-node details</p>
            </div>
        )
    }

    return (
        <div className="flex flex-col gap-2 p-3">
            {completedNodes.map((event, idx) => {
                const meta = NODE_REGISTRY[event.nodeType as StudioNodeType]
                const isError = event.type === 'node.error'
                const data = event.data ?? {}
                const dataEntries = Object.entries(data).filter(
                    ([k]) => k !== 'execution_id' && k !== 'correlation_id'
                )

                return (
                    <div
                        key={`${event.nodeId}-${idx}`}
                        className="rounded-lg border border-brand-main-700 bg-brand-main-800/50 overflow-hidden"
                    >
                        {/* Card header */}
                        <div className="flex items-center justify-between px-3 py-2 border-b border-brand-main-700/50">
                            <div className="flex items-center gap-2">
                                <div
                                    className="flex h-5 w-5 items-center justify-center rounded"
                                    style={{
                                        backgroundColor: meta ? `${meta.color}20` : '#374151',
                                        color: meta?.color ?? '#9CA3AF',
                                    }}
                                >
                                    <Icon
                                        icon={meta?.icon ?? 'lucide:box'}
                                        className="h-3 w-3"
                                    />
                                </div>
                                <span className="text-xs font-medium text-white">
                                    {event.nodeLabel || event.nodeType}
                                </span>
                            </div>
                            <div className="flex items-center gap-2">
                                {event.durationMs != null && (
                                    <span className="rounded bg-brand-main-700 px-1.5 py-0.5 text-[10px] text-brand-main-300 font-mono">
                                        {event.durationMs}ms
                                    </span>
                                )}
                                {isError ? (
                                    <Icon icon="lucide:x-circle" className="h-3.5 w-3.5 text-red-400" />
                                ) : (
                                    <Icon icon="lucide:check-circle" className="h-3.5 w-3.5 text-emerald-400" />
                                )}
                            </div>
                        </div>

                        {/* Error message */}
                        {isError && event.error && (
                            <div className="px-3 py-1.5 bg-red-500/10 border-b border-brand-main-700/50">
                                <p className="text-[10px] text-red-400 break-all">{event.error}</p>
                            </div>
                        )}

                        {/* Data fields */}
                        {dataEntries.length > 0 && (
                            <div className="divide-y divide-brand-main-700/30">
                                {dataEntries.map(([key, value]) => (
                                    <div
                                        key={key}
                                        className="flex items-start justify-between gap-3 px-3 py-1.5"
                                    >
                                        <span className="text-[10px] text-brand-main-400 whitespace-nowrap min-w-0 shrink-0">
                                            {formatFieldLabel(key)}
                                        </span>
                                        <div className="text-right min-w-0">
                                            {renderValue(key, value)}
                                        </div>
                                    </div>
                                ))}
                            </div>
                        )}
                    </div>
                )
            })}
        </div>
    )
}
