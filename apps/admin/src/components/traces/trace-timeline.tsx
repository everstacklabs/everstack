import { useQuery } from '@tanstack/react-query'
import { getTraceByID } from '@/server/traces'
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { Loader2 } from 'lucide-react'
import { useState } from 'react'
import { cn } from '@everstack/utils/functions/cn'

const { Tooltip, TooltipProvider } = ui

interface TraceTimelineProps {
    traceId: string
}

// Format duration from nanoseconds
function formatDuration(duration: number | bigint): string {
    const num = typeof duration === 'bigint' ? Number(duration) : duration
    const ms = num / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    return `${(ms / 1000).toFixed(2)}s`
}

// Get color based on status
function getStatusColor(statusCode: string): string {
    switch (statusCode) {
        case 'OK':
            return '#10b981' // green
        case 'ERROR':
            return '#ef4444' // red
        case 'UNSET':
        default:
            return '#6b7280' // gray
    }
}

// Build hierarchical structure from flat span list
function buildSpanHierarchy(spans: Span[]): Map<string, Span[]> {
    const hierarchy = new Map<string, Span[]>()

    spans.forEach(span => {
        const parentId = span.parentSpanId || 'root'
        if (!hierarchy.has(parentId)) {
            hierarchy.set(parentId, [])
        }
        hierarchy.get(parentId)!.push(span)
    })

    return hierarchy
}

// Calculate span depth for Y positioning
function calculateSpanDepth(
    span: Span,
    hierarchy: Map<string, Span[]>,
    depths: Map<string, number>,
    currentDepth: number = 0
): void {
    depths.set(span.spanId, currentDepth)

    const children = hierarchy.get(span.spanId) || []
    children.forEach(child => {
        calculateSpanDepth(child, hierarchy, depths, currentDepth + 1)
    })
}

interface TimelineSpanBarProps {
    span: Span
    startTime: bigint
    endTime: bigint
    depth: number
    maxDepth: number
    onClick?: () => void
}

function TimelineSpanBar({ span, startTime, endTime, depth, maxDepth, onClick }: TimelineSpanBarProps) {
    const [isHovered, setIsHovered] = useState(false)

    // Calculate position and width as percentages
    const totalDuration = Number(endTime - startTime)
    const spanStart = span.timestamp ? (BigInt(span.timestamp.seconds) * BigInt(1_000_000_000) + BigInt(span.timestamp.nanos)) : BigInt(0)
    const relativeStart = Number(spanStart - startTime) / totalDuration
    const spanDuration = typeof span.duration === 'bigint' ? span.duration : BigInt(span.duration || 0)
    const spanWidth = Number(spanDuration) / totalDuration

    const leftPercent = relativeStart * 100
    const widthPercent = spanWidth * 100

    // Calculate Y position based on depth
    const rowHeight = 40
    const topPosition = depth * rowHeight

    const color = getStatusColor(span.statusCode)

    return (
        <TooltipProvider>
            <Tooltip content={
                <div className="p-2 space-y-1">
                    <div className="font-semibold text-sm">{span.spanName}</div>
                    <div className="text-xs text-white/70">Duration: {formatDuration(span.duration)}</div>
                    <div className="text-xs text-white/70">Status: {span.statusCode}</div>
                    <div className="text-xs text-white/70">Kind: {span.spanKind}</div>
                </div>
            }>
                <div
                    className={cn(
                        "absolute rounded cursor-pointer transition-all",
                        isHovered && "ring-2 ring-white/50"
                    )}
                    style={{
                        left: `${leftPercent}%`,
                        width: `${Math.max(widthPercent, 0.5)}%`, // Minimum width for visibility
                        top: `${topPosition + 8}px`,
                        height: '24px',
                        backgroundColor: color,
                        opacity: isHovered ? 1 : 0.8,
                    }}
                    onMouseEnter={() => setIsHovered(true)}
                    onMouseLeave={() => setIsHovered(false)}
                    onClick={onClick}
                >
                    {/* Span label (only if wide enough) */}
                    {widthPercent > 5 && (
                        <div className="px-2 text-xs text-white truncate leading-6">
                            {span.spanName}
                        </div>
                    )}
                </div>
            </Tooltip>
        </TooltipProvider>
    )
}

export function TraceTimeline({ traceId }: TraceTimelineProps) {
    const { data: spans, isLoading, error } = useQuery({
        queryKey: ['trace-spans', traceId],
        queryFn: () => getTraceByID(traceId),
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
                Error loading trace timeline: {error instanceof Error ? error.message : 'Unknown error'}
            </div>
        )
    }

    if (!spans || spans.length === 0) {
        return (
            <div className="flex items-center justify-center h-64 text-white/70">
                No spans found for this trace
            </div>
        )
    }

    // Calculate timeline bounds (convert protobuf Timestamp to nanoseconds)
    const timestamps = spans
        .map(s => s.timestamp ? (BigInt(s.timestamp.seconds) * BigInt(1_000_000_000) + BigInt(s.timestamp.nanos)) : BigInt(0))
        .filter(t => t > BigInt(0))

    const startTime = timestamps.length > 0 ? timestamps.reduce((min, t) => t < min ? t : min) : BigInt(0)
    const endTimes = spans.map(s => {
        const ts = s.timestamp ? (BigInt(s.timestamp.seconds) * BigInt(1_000_000_000) + BigInt(s.timestamp.nanos)) : BigInt(0)
        const duration = typeof s.duration === 'bigint' ? s.duration : BigInt(s.duration || 0)
        return ts + duration
    })
    const endTime = endTimes.length > 0 ? endTimes.reduce((max, t) => t > max ? t : max) : BigInt(0)

    // Build hierarchy and calculate depths
    const hierarchy = buildSpanHierarchy(spans)
    const depths = new Map<string, number>()

    // Find root spans (no parent or parent not in list)
    const rootSpans = spans.filter(s => !s.parentSpanId || !spans.find(parent => parent.spanId === s.parentSpanId))
    rootSpans.forEach(root => {
        calculateSpanDepth(root, hierarchy, depths, 0)
    })

    const maxDepth = Math.max(...Array.from(depths.values()), 0)
    const timelineHeight = (maxDepth + 1) * 40 + 40 // rows + padding

    const totalDuration = endTime - startTime
    const totalMs = Number(totalDuration) / 1_000_000

    return (
        <div className="space-y-4 pb-4">
            {/* Timeline Header */}
            <div className="flex items-center justify-between px-4 py-2 bg-white/5 rounded">
                <div className="text-sm text-white/70">
                    Total Duration: <span className="text-white font-mono">{formatDuration(totalDuration)}</span>
                </div>
                <div className="text-sm text-white/70">
                    Spans: <span className="text-white font-mono">{spans.length}</span>
                </div>
            </div>

            {/* Timeline Canvas */}
            <div className="relative w-full overflow-x-auto">
                <div
                    className="relative w-full border border-white/10 rounded bg-black/20"
                    style={{ minHeight: `${timelineHeight}px` }}
                >
                    {/* Time markers */}
                    <div className="absolute top-0 left-0 right-0 h-6 border-b border-white/10 flex items-center px-2">
                        {[0, 25, 50, 75, 100].map(percent => (
                            <div
                                key={percent}
                                className="absolute text-xs text-white/50 font-mono"
                                style={{ left: `${percent}%`, transform: 'translateX(-50%)' }}
                            >
                                {((totalMs * percent) / 100).toFixed(0)}ms
                            </div>
                        ))}
                    </div>

                    {/* Grid lines */}
                    {[25, 50, 75].map(percent => (
                        <div
                            key={percent}
                            className="absolute top-6 bottom-0 border-l border-white/5"
                            style={{ left: `${percent}%` }}
                        />
                    ))}

                    {/* Span bars */}
                    <div className="relative pt-6">
                        {spans.map(span => (
                            <TimelineSpanBar
                                key={span.spanId}
                                span={span}
                                startTime={startTime}
                                endTime={endTime}
                                depth={depths.get(span.spanId) || 0}
                                maxDepth={maxDepth}
                            />
                        ))}
                    </div>
                </div>
            </div>

            {/* Legend */}
            <div className="flex items-center gap-4 px-4 text-xs">
                <div className="flex items-center gap-2">
                    <div className="w-4 h-4 rounded" style={{ backgroundColor: getStatusColor('OK') }} />
                    <span className="text-white/70">Success</span>
                </div>
                <div className="flex items-center gap-2">
                    <div className="w-4 h-4 rounded" style={{ backgroundColor: getStatusColor('ERROR') }} />
                    <span className="text-white/70">Error</span>
                </div>
                <div className="flex items-center gap-2">
                    <div className="w-4 h-4 rounded" style={{ backgroundColor: getStatusColor('UNSET') }} />
                    <span className="text-white/70">Unset</span>
                </div>
            </div>
        </div>
    )
}


