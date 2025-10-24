import { ui } from '@everstack/ui'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import dayjs from 'dayjs'
import { useState } from 'react'
import { ChevronDown, ChevronUp } from 'lucide-react'

const { Card, Badge } = ui

interface TraceOverviewProps {
    trace: Trace
}

// Format duration from nanoseconds
function formatDuration(duration: number | bigint): string {
    const num = typeof duration === 'bigint' ? Number(duration) : duration
    const ms = num / 1_000_000
    if (ms < 1000) return `${ms.toFixed(0)}ms`
    return `${(ms / 1000).toFixed(2)}s`
}

// Format timestamp to absolute time
function formatTimestamp(timestamp: any): string {
    if (!timestamp) return 'N/A'
    if (timestamp.toDate) {
        return dayjs(timestamp.toDate()).format('YYYY-MM-DD HH:mm:ss')
    }
    // Handle protobuf Timestamp with seconds as BigInt or number
    const seconds = typeof timestamp.seconds === 'bigint' ? Number(timestamp.seconds) : timestamp.seconds
    const date = new Date(seconds * 1000)
    return dayjs(date).format('YYYY-MM-DD HH:mm:ss')
}

// Format cost
function formatCost(cost: number): string {
    if (!cost || cost === 0) return '$0.0000'
    if (cost < 0.0001) return '<$0.0001'
    return `$${cost.toFixed(4)}`
}

// JSON Viewer component with collapsible sections
function JsonViewer({ data, title }: { data: string; title: string }) {
    const [isExpanded, setIsExpanded] = useState(false)

    if (!data || data === '') {
        return (
            <div className="space-y-2">
                <h3 className="text-sm font-semibold text-white/90">{title}</h3>
                <div className="text-xs text-white/50 italic">No data available</div>
            </div>
        )
    }

    let parsed: any
    let isJson = false
    try {
        parsed = JSON.parse(data)
        isJson = true
    } catch {
        parsed = data
    }

    return (
        <div className="space-y-2">
            <div className="flex items-center justify-between">
                <h3 className="text-sm font-semibold text-white/90">{title}</h3>
                <button
                    onClick={() => setIsExpanded(!isExpanded)}
                    className="flex items-center gap-1 text-xs text-white/70 hover:text-white transition-colors"
                >
                    {isExpanded ? (
                        <>
                            <span>Collapse</span>
                            <ChevronUp className="size-3" />
                        </>
                    ) : (
                        <>
                            <span>Expand</span>
                            <ChevronDown className="size-3" />
                        </>
                    )}
                </button>
            </div>
            <div
                className={`bg-black/30 rounded p-3 border border-white/10 overflow-auto transition-all ${isExpanded ? 'max-h-96' : 'max-h-32'
                    }`}
            >
                <pre className="text-xs text-white/80 font-mono whitespace-pre-wrap break-words">
                    {isJson ? JSON.stringify(parsed, null, 2) : data}
                </pre>
            </div>
        </div>
    )
}

// Metadata section
function MetadataSection({ trace }: { trace: Trace }) {
    return (
        <Card className="bg-white/5 border-white/10 p-4 space-y-3">
            <h3 className="text-sm font-semibold text-white/90 mb-3">Metadata</h3>
            <div className="grid grid-cols-2 gap-3">
                <div>
                    <div className="text-xs text-white/50 mb-1">User ID</div>
                    <div className="text-sm text-white/90 font-mono">
                        {trace.userId || '-'}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Session ID</div>
                    <div className="text-sm text-white/90 font-mono truncate" title={trace.sessionId}>
                        {trace.sessionId || '-'}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Tenant ID</div>
                    <div className="text-sm text-white/90 font-mono">
                        {trace.tenantId || '-'}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Status</div>
                    <Badge variant={trace.status === 'success' ? 'success' : 'error'} className="text-xs">
                        {trace.status.toUpperCase()}
                    </Badge>
                </div>
            </div>
        </Card>
    )
}

// Trace metrics section
function MetricsSection({ trace }: { trace: Trace }) {
    return (
        <Card className="bg-white/5 border-white/10 p-4 space-y-3">
            <h3 className="text-sm font-semibold text-white/90 mb-3">Metrics</h3>
            <div className="grid grid-cols-2 gap-3">
                <div>
                    <div className="text-xs text-white/50 mb-1">Start Time</div>
                    <div className="text-sm text-white/90 font-mono">
                        {formatTimestamp(trace.startTime)}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">End Time</div>
                    <div className="text-sm text-white/90 font-mono">
                        {formatTimestamp(trace.endTime)}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Duration</div>
                    <div className="text-sm text-white/90 font-mono">
                        {formatDuration(trace.totalDuration)}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Span Count</div>
                    <div className="text-sm text-white/90 font-mono">
                        {trace.spanCount}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Error Count</div>
                    <div className="text-sm text-white/90 font-mono">
                        {trace.errorCount}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Total Cost</div>
                    <div className="text-sm text-white/90 font-mono">
                        {formatCost(trace.totalCost)}
                    </div>
                </div>
            </div>
        </Card>
    )
}

// Model information section
function ModelSection({ trace }: { trace: Trace }) {
    return (
        <Card className="bg-white/5 border-white/10 p-4 space-y-3 mb-4">
            <h3 className="text-sm font-semibold text-white/90 mb-3">Model Information</h3>
            <div className="grid grid-cols-2 gap-3">
                <div>
                    <div className="text-xs text-white/50 mb-1">Requested Model</div>
                    <div className="text-sm text-white/90">
                        {trace.requestedModel || '-'}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Served Model</div>
                    <div className="text-sm text-white/90">
                        {trace.servedModel || '-'}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">LLM Model</div>
                    <div className="text-sm text-white/90">
                        {trace.llmModel || '-'}
                    </div>
                </div>
                <div>
                    <div className="text-xs text-white/50 mb-1">Provider</div>
                    <div className="text-sm text-white/90">
                        {trace.provider || '-'}
                    </div>
                </div>
            </div>
        </Card>
    )
}

export function TraceOverview({ trace }: TraceOverviewProps) {
    return (
        <div className="h-full overflow-y-auto scrollbar-macos space-y-4">
            <div className="h-full flex flex-col justify-start">
                {/* Metadata Grid */}
                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                    <MetricsSection trace={trace} />
                    <MetadataSection trace={trace} />
                </div>

                {/* Model Information */}
                <ModelSection trace={trace} />

                {/* Model Parameters */}
                {trace.modelParameters && (
                    <Card className="bg-white/5 border-white/10 p-4">
                        <JsonViewer data={trace.modelParameters} title="Model Parameters" />
                    </Card>
                )}

                {/* Input/Output */}
                <Card className="bg-white/5 border-white/10 p-4">
                    <JsonViewer data={trace.traceInput} title="Input" />
                </Card>

                <Card className="bg-white/5 border-white/10 p-4">
                    <JsonViewer data={trace.traceOutput} title="Output" />
                </Card>
            </div>
        </div>
    )
}

