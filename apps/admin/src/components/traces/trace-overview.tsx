import { ui } from '@everstack/ui'
import { JsonBlock } from '@everstack/ui/components'
import type { Trace, Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import dayjs from 'dayjs'
import { useState } from 'react'
import {
    ChevronDown, ChevronUp, Activity, DollarSign, Zap,
    Server, AlertCircle, MessageSquare, Sparkles,
    FileText, Target, Network, Info
} from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'

const { Badge, Tabs, TabsContent, TabsList, TabsTrigger } = ui

interface TraceOverviewProps {
    trace: Trace
    selectedSpan?: Span
    allSpans?: Span[]
}

// --- Formatters ---

function formatDuration(duration: number | bigint): string {
    const num = typeof duration === 'bigint' ? Number(duration) : duration
    const ms = num / 1_000_000
    if (ms < 1) return `${(ms * 1000).toFixed(0)}µs`
    if (ms < 1000) return `${ms.toFixed(2)}ms`
    return `${(ms / 1000).toFixed(3)}s`
}

function formatTimestamp(timestamp: any): string {
    if (!timestamp) return 'N/A'
    if (timestamp.toDate) {
        return dayjs(timestamp.toDate()).format('MMM D, HH:mm:ss.SSS')
    }
    const seconds = typeof timestamp.seconds === 'bigint' ? Number(timestamp.seconds) : timestamp.seconds
    const date = new Date(seconds * 1000)
    return dayjs(date).format('MMM D, HH:mm:ss.SSS')
}

function formatCost(cost: number): string {
    if (!cost || cost === 0) return '$0.0000'
    if (cost < 0.0001) return '<$0.0001'
    return `$${cost.toFixed(5)}`
}

function formatTokens(tokens: number | string): string {
    const num = typeof tokens === 'string' ? parseInt(tokens) : tokens
    if (!num || isNaN(num)) return '0'
    return num.toLocaleString()
}

function safeToString(value: any): string {
    if (value === null || value === undefined) return ''
    if (typeof value === 'string') return value
    if (typeof value === 'number' || typeof value === 'boolean') return String(value)
    if (typeof value === 'object') return JSON.stringify(value)
    return String(value)
}

// --- Components ---

// Modern Stat Card - Flat, clean, consistent
function StatCard({ label, value, icon: Icon, variant = 'default', subValue }: {
    label: string
    value: string | number
    icon: any
    variant?: 'default' | 'success' | 'error' | 'warning' | 'info'
    subValue?: string
}) {
    const variants = {
        default: "text-zinc-400 bg-zinc-500/5 border-zinc-500/10",
        success: "text-emerald-400 bg-emerald-500/5 border-emerald-500/10",
        error: "text-rose-400 bg-rose-500/5 border-rose-500/10",
        warning: "text-amber-400 bg-amber-500/5 border-amber-500/10",
        info: "text-sky-400 bg-sky-500/5 border-sky-500/10"
    }

    return (
        <div className={cn(
            "flex flex-col p-3 rounded-lg border transition-all",
            "bg-white/[0.02] border-white/[0.06] hover:border-white/[0.12]"
        )}>
            <div className="flex items-center gap-2 mb-1.5">
                <Icon className={cn("size-3.5", variants[variant].split(' ')[0])} />
                <span className="text-[11px] font-medium text-zinc-500 uppercase tracking-wider">{label}</span>
            </div>
            <div className="flex items-baseline gap-2">
                <div className="text-lg font-semibold text-zinc-100 tracking-tight">{value}</div>
                {subValue && <div className="text-xs text-zinc-500">{subValue}</div>}
            </div>
        </div>
    )
}

// Property Row - Clean key-value pair
function PropertyRow({ label, value, mono = false }: { label: string; value: React.ReactNode; mono?: boolean }) {
    if (!value) return null
    return (
        <div className="flex items-start justify-between py-2 border-b border-white/[0.04] last:border-0 gap-4">
            <span className="text-xs font-medium text-zinc-500 shrink-0 pt-0.5">{label}</span>
            <span className={cn(
                "text-xs text-zinc-300 text-right break-all",
                mono && "font-mono text-zinc-400"
            )}>
                {value}
            </span>
        </div>
    )
}

// Section Container - Standardized box
function Section({ title, icon: Icon, children, className }: { title: string; icon?: any; children: React.ReactNode; className?: string }) {
    return (
        <div className={cn("rounded-lg border border-white/[0.06] bg-white/[0.01] overflow-hidden", className)}>
            {(title || Icon) && (
                <div className="px-3 py-2 border-b border-white/[0.06] bg-white/[0.01] flex items-center gap-2">
                    {Icon && <Icon className="size-3.5 text-zinc-500" />}
                    <h3 className="text-xs font-semibold text-zinc-400 uppercase tracking-wider">{title}</h3>
                </div>
            )}
            <div className="p-3">
                {children}
            </div>
        </div>
    )
}

// Collapsible JSON Section
function JsonSection({ title, data, icon: Icon }: { title: string; data: any; icon: any }) {
    const [isExpanded, setIsExpanded] = useState(false)

    if (!data) return null

    let parsed = data
    if (typeof data === 'string') {
        try {
            parsed = JSON.parse(data)
        } catch {
            // keep as string
        }
    }

    const isEmpty = typeof parsed === 'object' && Object.keys(parsed).length === 0

    if (isEmpty) return null

    return (
        <div className="rounded-lg border border-white/[0.06] bg-white/[0.01] overflow-hidden">
            <button
                onClick={() => setIsExpanded(!isExpanded)}
                className="w-full px-3 py-2 border-b border-white/[0.06] bg-white/[0.01] flex items-center justify-between hover:bg-white/[0.02] transition-colors"
            >
                <div className="flex items-center gap-2">
                    <Icon className="size-3.5 text-zinc-500" />
                    <h3 className="text-xs font-semibold text-zinc-400 uppercase tracking-wider">{title}</h3>
                </div>
                {isExpanded ? <ChevronUp className="size-3 text-zinc-600" /> : <ChevronDown className="size-3 text-zinc-600" />}
            </button>

            {isExpanded && (
                <div className="bg-zinc-950/30 border-b border-white/[0.04] last:border-0">
                    <JsonBlock code={parsed} />
                </div>
            )}
        </div>
    )
}

// --- Helpers ---

function getAttr(span: Span, key: string, fallback?: any) {
    return span.spanAttributes?.[key] ?? fallback
}

function getMetric(span: Span, key: string): number {
    const val = span.spanAttributes?.[key]
    return val ? Number(val) : 0
}

// --- Views ---

function SpanOverview({ span, allSpans }: { span: Span; allSpans?: Span[] }) {
    // Recursively find all descendant spans (children, grandchildren, etc.)
    const getDescendants = (spanId: string): Span[] => {
        const directChildren = allSpans?.filter(s => s.parentSpanId === spanId) || []
        const allDescendants = [...directChildren]
        for (const child of directChildren) {
            allDescendants.push(...getDescendants(child.spanId))
        }
        return allDescendants
    }

    const descendantSpans = getDescendants(span.spanId)

    // Aggregate metrics from descendants if not present on this span
    const spanInputTokens = getMetric(span, 'llm.tokens.input')
    const spanOutputTokens = getMetric(span, 'llm.tokens.output')
    const spanTotalTokens = getMetric(span, 'llm.tokens.total')
    const spanTotalCost = getMetric(span, 'llm.cost.total')

    // Aggregate from all descendants if needed
    const descendantTotalCost = descendantSpans.reduce((sum, child) => sum + getMetric(child, 'llm.cost.total'), 0)
    const descendantInputTokens = descendantSpans.reduce((sum, child) => sum + getMetric(child, 'llm.tokens.input'), 0)
    const descendantOutputTokens = descendantSpans.reduce((sum, child) => sum + getMetric(child, 'llm.tokens.output'), 0)

    // Use descendant values if span doesn't have them (check for actual presence, not just falsy)
    const inputTokens = spanInputTokens > 0 ? spanInputTokens : descendantInputTokens
    const outputTokens = spanOutputTokens > 0 ? spanOutputTokens : descendantOutputTokens
    const totalTokens = spanTotalTokens > 0 ? spanTotalTokens : (inputTokens + outputTokens)
    const totalCost = spanTotalCost > 0 ? spanTotalCost : descendantTotalCost
    const duration = span.duration

    // Metadata - try span first, then aggregate from descendants
    const spanModel = getAttr(span, 'model.resolved') || getAttr(span, 'llm.request.model') || getAttr(span, 'llm.response.model')
    const descendantModel = descendantSpans.find(c => getAttr(c, 'llm.request.model') || getAttr(c, 'llm.response.model'))
    const model = spanModel || (descendantModel ? (getAttr(descendantModel, 'llm.request.model') || getAttr(descendantModel, 'llm.response.model')) : null)

    const provider = getAttr(span, 'model.provider') || getAttr(span, 'provider')
    const temp = getMetric(span, 'request.temperature')

    // Status
    const isError = span.statusCode === 'ERROR'
    const statusColor = isError ? 'text-rose-400' : 'text-emerald-400'

    return (
        <div className="space-y-6 pb-10">
            {/* Header */}
            <div className="flex flex-col gap-4">
                <div className="flex items-start justify-between">
                    <div className="space-y-1">
                        <div className="flex items-center gap-2">
                            <Badge variant="outline" className={cn("px-1.5 py-0 text-[10px] border-white/10 bg-white/5 uppercase tracking-wider", statusColor)}>
                                {span.statusCode}
                            </Badge>
                            <span className="text-xs font-mono text-zinc-500">{span.spanId}</span>
                        </div>
                        <h2 className="text-xl font-semibold text-white tracking-tight">{span.spanName}</h2>
                    </div>
                    <div className="text-right">
                        <div className="text-2xl font-mono font-medium text-white tracking-tight">{formatDuration(duration)}</div>
                        <div className="text-xs text-zinc-500">Duration</div>
                    </div>
                </div>
            </div>

            {/* Key Metrics Grid */}
            <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
                <StatCard
                    label="Tokens"
                    value={formatTokens(totalTokens)}
                    subValue={inputTokens ? `${formatTokens(inputTokens)} in / ${formatTokens(outputTokens)} out` : undefined}
                    icon={Zap}
                    variant="info"
                />
                <StatCard
                    label="Cost"
                    value={formatCost(totalCost)}
                    icon={DollarSign}
                    variant={totalCost > 0.01 ? 'warning' : 'default'}
                />
                <StatCard
                    label="Model"
                    value={model || 'N/A'}
                    icon={Server}
                    variant="info"
                />
                <StatCard
                    label="Provider"
                    value={provider || 'N/A'}
                    icon={Network}
                    variant="default"
                />
            </div>

            {/* Tabs for Details */}
            <Tabs defaultValue="details" className="w-full">
                <TabsList className="w-full grid grid-cols-3 bg-white/[0.02] border border-white/[0.06] p-1 rounded-lg mb-4">
                    <TabsTrigger value="details" className="text-xs font-medium data-[state=active]:bg-white/[0.08] data-[state=active]:text-white">Details</TabsTrigger>
                    <TabsTrigger value="payloads" className="text-xs font-medium data-[state=active]:bg-white/[0.08] data-[state=active]:text-white">Payloads</TabsTrigger>
                    <TabsTrigger value="attributes" className="text-xs font-medium data-[state=active]:bg-white/[0.08] data-[state=active]:text-white">Attributes</TabsTrigger>
                </TabsList>

                <TabsContent value="details" className="space-y-4">
                    <Section title="Model Configuration" icon={Target}>
                        <PropertyRow label="Requested Model" value={getAttr(span, 'model.requested')} mono />
                        <PropertyRow label="Resolved Model" value={getAttr(span, 'model.resolved')} mono />
                        <PropertyRow label="Provider" value={getAttr(span, 'model.provider')} />
                        <PropertyRow label="Temperature" value={temp || 'N/A'} mono />
                        <PropertyRow label="Max Tokens" value={getMetric(span, 'request.max_tokens') || 'N/A'} mono />
                    </Section>

                    <Section title="Execution" icon={Activity}>
                        <PropertyRow label="Start Time" value={formatTimestamp(span.timestamp)} mono />
                        <PropertyRow label="Duration" value={formatDuration(span.duration)} mono />
                        <PropertyRow label="Status Code" value={span.statusCode} />
                        <PropertyRow label="Status Message" value={span.statusMessage} />
                    </Section>

                    <Section title="Usage & Cost" icon={DollarSign}>
                        <PropertyRow label="Input Tokens" value={formatTokens(inputTokens)} mono />
                        <PropertyRow label="Output Tokens" value={formatTokens(outputTokens)} mono />
                        <PropertyRow label="Total Tokens" value={formatTokens(totalTokens)} mono />
                        <PropertyRow label="Total Cost" value={formatCost(totalCost)} mono />
                    </Section>
                </TabsContent>

                <TabsContent value="payloads" className="space-y-4">
                    <JsonSection
                        title="Request Messages"
                        data={getAttr(span, 'llm.request.messages')}
                        icon={MessageSquare}
                    />
                    <JsonSection
                        title="Response Choices"
                        data={getAttr(span, 'llm.response.choices')}
                        icon={Sparkles}
                    />
                    <JsonSection
                        title="Model Parameters"
                        data={getAttr(span, 'llm.request.model_parameters')}
                        icon={Target}
                    />
                </TabsContent>

                <TabsContent value="attributes">
                    <Section title="All Attributes" icon={FileText}>
                        <div className="space-y-0">
                            {Object.entries(span.spanAttributes || {}).map(([k, v]) => (
                                <PropertyRow key={k} label={k} value={safeToString(v)} mono />
                            ))}
                        </div>
                    </Section>
                </TabsContent>
            </Tabs>
        </div>
    )
}

function TraceDetail({ trace }: { trace: Trace }) {
    return (
        <div className="space-y-6 pb-10">
            {/* Header */}
            <div className="flex flex-col gap-4">
                <div className="flex items-start justify-between">
                    <div className="space-y-1">
                        <div className="flex items-center gap-2">
                            <Badge variant="outline" className={cn("px-1.5 py-0 text-[10px] border-white/10 bg-white/5 uppercase tracking-wider", trace.status === 'success' ? 'text-emerald-400' : 'text-rose-400')}>
                                {trace.status}
                            </Badge>
                            <span className="text-xs font-mono text-zinc-500">{trace.traceId}</span>
                        </div>
                        <h2 className="text-xl font-semibold text-white tracking-tight">Trace Overview</h2>
                    </div>
                    <div className="text-right">
                        <div className="text-2xl font-mono font-medium text-white tracking-tight">{formatDuration(trace.totalDuration)}</div>
                        <div className="text-xs text-zinc-500">Total Duration</div>
                    </div>
                </div>
            </div>

            {/* Stats Grid */}
            <div className="grid grid-cols-2 sm:grid-cols-3 gap-3">
                <StatCard
                    label="Spans"
                    value={trace.spanCount}
                    icon={Activity}
                    variant="default"
                />
                <StatCard
                    label="Total Cost"
                    value={formatCost(trace.totalCost)}
                    icon={DollarSign}
                    variant={trace.totalCost > 0.01 ? 'warning' : 'default'}
                />
                <StatCard
                    label="Errors"
                    value={trace.errorCount}
                    icon={AlertCircle}
                    variant={trace.errorCount > 0 ? 'error' : 'success'}
                />
            </div>

            {/* Details */}
            <div className="grid grid-cols-1 gap-4">
                <Section title="Trace Context" icon={Info}>
                    <PropertyRow label="Trace ID" value={trace.traceId} mono />
                    <PropertyRow label="User ID" value={trace.userId} mono />
                    <PropertyRow label="Session ID" value={trace.sessionId} mono />
                    <PropertyRow label="Tenant ID" value={trace.tenantId} mono />
                </Section>

                <Section title="Model Information" icon={Server}>
                    <PropertyRow label="Requested Model" value={trace.requestedModel} mono />
                    <PropertyRow label="Served Model" value={trace.servedModel} mono />
                    <PropertyRow label="Provider" value={trace.provider} />
                </Section>

                <div className="space-y-4">
                    <JsonSection title="Trace Input" data={trace.traceInput} icon={MessageSquare} />
                    <JsonSection title="Trace Output" data={trace.traceOutput} icon={Sparkles} />
                    <JsonSection title="Metadata" data={trace.metadata} icon={FileText} />
                </div>
            </div>
        </div>
    )
}

export function TraceOverview({ trace, selectedSpan, allSpans }: TraceOverviewProps) {
    // No internal ScrollArea or h-full to allow parent to handle scrolling
    return (
        <div className="w-full px-4 py-2">
            {selectedSpan ? (
                <SpanOverview span={selectedSpan} allSpans={allSpans} />
            ) : (
                <TraceDetail trace={trace} />
            )}
        </div>
    )
}