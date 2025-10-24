import { useQuery } from '@tanstack/react-query'
import { getTraceTree } from '@/server/traces'
import type { SpanTreeNode, Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { ChevronDown, ChevronRight, Loader2 } from 'lucide-react'
import { useState } from 'react'
import { cn } from '@everstack/utils/functions/cn'

const { Badge, Collapsible, CollapsibleTrigger, CollapsibleContent } = ui

interface TraceTreeViewProps {
    traceId: string
}

// Format duration from nanoseconds
function formatDuration(duration: number | bigint): string {
    const num = typeof duration === 'bigint' ? Number(duration) : duration
    const ms = num / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    return `${(ms / 1000).toFixed(2)}s`
}

// Calculate percentage of total duration
function calculatePercentage(spanDuration: number | bigint, totalDuration: number | bigint): string {
    const spanMs = typeof spanDuration === 'bigint' ? Number(spanDuration) : spanDuration
    const totalMs = typeof totalDuration === 'bigint' ? Number(totalDuration) : totalDuration
    if (totalMs === 0) return '0%'
    return `${((spanMs / totalMs) * 100).toFixed(1)}%`
}

// Get color based on span kind
function getSpanKindColor(spanKind: string): string {
    switch (spanKind) {
        case 'INTERNAL':
        case 'Internal':
        case 'CLIENT':
        case 'Client':
        case 'SERVER':
        case 'Server':
        case 'PRODUCER':
        case 'Producer':
            return 'bg-orange-500/20 text-orange-400 border-orange-500/30'
        case 'CONSUMER':
        case 'Consumer':
            return 'bg-yellow-500/20 text-yellow-400 border-yellow-500/30'
        default:
    }
}

interface SpanNodeProps {
    node: SpanTreeNode
    totalDuration: number | bigint
    depth: number
}

function SpanNode({ node, totalDuration, depth }: SpanNodeProps) {
    const [isOpen, setIsOpen] = useState(true)
    const hasChildren = node.children && node.children.length > 0
    const span = node.span

    if (!span) return null

    const statusBadgeVariant = span.statusCode === 'ERROR' ? 'error' : span.statusCode === 'OK' ? 'success' : 'default'

    return (
        <div className="w-full">
            <Collapsible open={isOpen} onOpenChange={setIsOpen}>
                <div className={cn(
                    "group flex items-start gap-2 p-2 rounded hover:bg-white/5 transition-colors",
                    "border-l-2 border-white/10"
                )} style={{ marginLeft: `${depth * 20}px` }}>
                    {hasChildren ? (
                        <CollapsibleTrigger asChild>
                            <button className="mt-1 text-white/70 hover:text-white">
                                {isOpen ? (
                                    <ChevronDown className="size-4" />
                                ) : (
                                    <ChevronRight className="size-4" />
                                )}
                            </button>
                        </CollapsibleTrigger>
                    ) : (
                        <div className="w-4 mt-1" />
                    )}

                    <div className="flex-1 min-w-0 space-y-2">
                        {/* Span Header */}
                        <div className="flex items-center gap-2 flex-wrap">
                            <span className="text-sm font-medium text-white/90">{span.spanName}</span>
                            <Badge
                                variant={statusBadgeVariant}
                                className="text-[10px] px-1.5 py-0"
                            >
                                {span.statusCode}
                            </Badge>
                            <span className={cn(
                                "text-xs px-1.5 py-0.5 rounded border",
                                getSpanKindColor(span.spanKind)
                            )}>
                                {span.spanKind}
                            </span>
                        </div>

                        {/* Duration Info */}
                        <div className="flex items-center gap-3 text-xs text-white/60">
                            <span className="font-mono">{formatDuration(span.duration)}</span>
                            <span>({calculatePercentage(span.duration, totalDuration)})</span>
                        </div>

                        {/* Key Attributes */}
                        {span.spanAttributes && Object.keys(span.spanAttributes).length > 0 && (
                            <div className="grid grid-cols-2 gap-2 text-xs">
                                {/* Show important attributes */}
                                {span.spanAttributes['llm.model'] && (
                                    <div className="flex gap-1">
                                        <span className="text-white/50">Model:</span>
                                        <span className="text-white/80">{span.spanAttributes['llm.model']}</span>
                                    </div>
                                )}
                                {span.spanAttributes['llm.provider'] && (
                                    <div className="flex gap-1">
                                        <span className="text-white/50">Provider:</span>
                                        <span className="text-white/80">{span.spanAttributes['llm.provider']}</span>
                                    </div>
                                )}
                                {span.spanAttributes['llm.tokens.total'] && (
                                    <div className="flex gap-1">
                                        <span className="text-white/50">Tokens:</span>
                                        <span className="text-white/80">{span.spanAttributes['llm.tokens.total']}</span>
                                    </div>
                                )}
                                {span.spanAttributes['llm.cost'] && (
                                    <div className="flex gap-1">
                                        <span className="text-white/50">Cost:</span>
                                        <span className="text-white/80">${span.spanAttributes['llm.cost']}</span>
                                    </div>
                                )}
                                {span.spanAttributes['latency_ms'] && (
                                    <div className="flex gap-1">
                                        <span className="text-white/50">Latency:</span>
                                        <span className="text-white/80">{span.spanAttributes['latency_ms']}ms</span>
                                    </div>
                                )}
                            </div>
                        )}
                    </div>
                </div>

                {hasChildren && (
                    <CollapsibleContent>
                        <div className="space-y-1">
                            {node.children.map((child, idx) => (
                                <SpanNode
                                    key={child.span?.spanId || idx}
                                    node={child}
                                    totalDuration={totalDuration}
                                    depth={depth + 1}
                                />
                            ))}
                        </div>
                    </CollapsibleContent>
                )}
            </Collapsible>
        </div>
    )
}

export function TraceTreeView({ traceId }: TraceTreeViewProps) {
    const { data: treeRoot, isLoading, error } = useQuery({
        queryKey: ['trace-tree', traceId],
        queryFn: () => getTraceTree(traceId),
        enabled: !!traceId,
    })

    if (isLoading) {
        return (
            <div className="flex items-center justify-center h-64">
                <Loader2 className="size-6 animate-spin text-white/70" />
            </div>
        )
    }

    if (error) {
        return (
            <div className="flex items-center justify-center h-64 text-red-400">
                Error loading trace tree: {error instanceof Error ? error.message : 'Unknown error'}
            </div>
        )
    }

    if (!treeRoot || !treeRoot.span) {
        return (
            <div className="flex items-center justify-center h-64 text-white/70">
                No trace data found
            </div>
        )
    }

    // Get total duration from root span
    const totalDuration = treeRoot.span.duration

    return (
        <div className="space-y-2 pb-4">
            <SpanNode
                node={treeRoot}
                totalDuration={totalDuration}
                depth={0}
            />
        </div>
    )
}


