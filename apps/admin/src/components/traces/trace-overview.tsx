import { ui } from '@everstack/ui'
import { JsonBlock } from '@everstack/ui/components'
import type { Trace, Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import dayjs from 'dayjs'
import { useState } from 'react'
import {
    Activity, DollarSign, Zap,
    Server, MessageSquare, Sparkles,
    FileText, Target, Network, Info, Layers,
    Clock, Copy, Check, ChevronDown, ChevronUp,
} from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { getAttr, getMetric } from '@/utils/traces-common'
import { getSpanDisplayConfig } from '@/utils/span-title-name-map'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { extractTraceSummary } from '@/utils/trace-summary'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'

import { ProviderDisplay } from '../providers/provider-icon'

const { Badge, Tabs, TabsContent, TabsList, TabsTrigger, Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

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

function CopyButton({ text }: { text: string }) {
    const [copied, setCopied] = useState(false)

    const handleCopy = async () => {
        await copyToClipboard(text)
        setCopied(true)
        setTimeout(() => setCopied(false), 2000)
    }

    return (
        <Button
            variant="ghost"
            size="icon"
            className="h-6 w-6 text-zinc-500 hover:text-zinc-300"
            onClick={handleCopy}
        >
            {copied ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}
        </Button>
    )
}

function MetricItem({ icon: Icon, label, value, subValue, highlight }: {
    icon: any
    label: string
    value: string | number
    subValue?: string
    highlight?: boolean
}) {
    return (
        <div className="flex items-center gap-3 px-2 py-1 rounded-md bg-white/[0.02] border border-white/[0.04]">
            <div className={cn(
                "p-2 rounded-full bg-white/[0.03]",
                highlight ? "text-emerald-400" : "text-zinc-400"
            )}>
                <Icon className="size-4" />
            </div>
            <div className="flex flex-col">
                <span className="text-[10px] uppercase tracking-wider font-semibold text-zinc-500">{label}</span>
                <div className="flex gap-1.5">
                    <span className={cn(
                        "text-xs font-medium",
                        highlight ? "text-emerald-100" : "text-zinc-200"
                    )}>
                        {value}
                    </span>
                    {subValue && <span className="text-[10px] text-zinc-500">{subValue}</span>}
                </div>
            </div>
        </div>
    )
}

function PropertyRow({ label, value, mono = false, copyable = false }: {
    label: string
    value: React.ReactNode
    mono?: boolean
    copyable?: boolean
}) {
    if (!value) return null
    return (
        <div className="flex items-center justify-between border-b border-white/[0.04] last:border-0 nth-last-[2]:border-0 group">
            <span className="text-xs font-medium text-zinc-500 shrink-0">{label}</span>
            <div className="flex items-center gap-2 min-w-0">
                <span className={cn(
                    "text-xs text-zinc-300 text-right truncate",
                    mono && "font-mono text-zinc-400"
                )}>
                    {value}
                </span>
                {copyable && typeof value === 'string' && (
                    <div className="opacity-0 group-hover:opacity-100 transition-opacity">
                        <CopyButton text={value} />
                    </div>
                )}
            </div>
        </div>
    )
}

function Section({ title, icon: Icon, children, className, action }: {
    title: string
    icon?: any
    children: React.ReactNode
    className?: string
    action?: React.ReactNode
}) {
    return (
        <div className={cn("rounded-lg border border-white/[0.06] bg-white/[0.01] overflow-hidden", className)}>
            {(title || Icon) && (
                <div className="px-3 py-2 border-b border-white/[0.06] bg-white/[0.01] flex items-center justify-between">
                    <div className="flex items-center gap-2">
                        {Icon && <Icon className="size-3.5 text-zinc-500" />}
                        <h3 className="text-xs font-semibold text-zinc-400 uppercase tracking-wider">{title}</h3>
                    </div>
                    {action}
                </div>
            )}
            <div className="p-3">
                {children}
            </div>
        </div>
    )
}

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

function DataViewer({ title, icon: Icon, data, copyValue }: {
    title: string
    icon: any
    data: any
    copyValue?: string
}) {
    const [viewMode, setViewMode] = useState<'pretty' | 'json'>('pretty')

    let parsedData = data
    let isJson = false

    if (typeof data === 'string') {
        try {
            parsedData = JSON.parse(data)
            isJson = true
        } catch {
            // not json
        }
    } else if (typeof data === 'object' && data !== null) {
        isJson = true
    }

    // If it's not JSON, force pretty mode (which is just text)
    // But we still want to allow "JSON" mode if it's a string that *looks* like JSON?
    // Actually if it's not valid JSON, "JSON" mode doesn't make much sense other than just showing the string.
    // Let's just disable the toggle if it's not structured data.
    const canToggle = isJson

    const renderPretty = () => {
        if (!isJson) {
            return <div className="p-4 text-sm text-zinc-300 font-mono whitespace-pre-wrap">{String(data)}</div>
        }

        // Handle Chat Messages Array
        if (Array.isArray(parsedData) && parsedData.every(item => typeof item === 'object' && (item.role || item.content))) {
            return (
                <div className="flex flex-col gap-3 p-4">
                    {parsedData.map((msg, idx) => (
                        <div key={idx} className="flex flex-col gap-1.5">
                            <div className="flex items-center gap-2">
                                <Badge variant="outline" className={cn(
                                    "text-[10px] uppercase tracking-wider px-1.5 py-0",
                                    msg.role === 'user' ? "text-sky-400 border-sky-500/20 bg-sky-500/5" :
                                        msg.role === 'assistant' ? "text-emerald-400 border-emerald-500/20 bg-emerald-500/5" :
                                            "text-zinc-400 border-zinc-500/20 bg-zinc-500/5"
                                )}>
                                    {msg.role || 'Unknown'}
                                </Badge>
                            </div>

                            {
                                msg.content.map((content: any, idx: number) => (
                                    <div key={idx} className="text-sm text-zinc-300 whitespace-pre-wrap rounded-md">
                                        {content.text}
                                    </div>
                                ))
                            }
                        </div>
                    ))}
                </div>
            )
        }

        // Handle Single Message Object
        if (typeof parsedData === 'object' && (parsedData.role || parsedData.content)) {
            return (
                <div className="flex flex-col gap-1.5 p-4">
                    <div className="flex items-center gap-2">
                        <Badge variant="outline" className="text-[10px] uppercase tracking-wider px-1.5 py-0 text-zinc-400 border-zinc-500/20 bg-zinc-500/5">
                            {parsedData.role || 'Message'}
                        </Badge>
                    </div>
                    <div className="text-sm text-zinc-300 whitespace-pre-wrap rounded-md p-3">
                        {parsedData.content?.map((content: any, idx: number) => (
                            <div key={idx} className="text-sm text-zinc-300 whitespace-pre-wrap rounded-md">
                                {content.text}
                            </div>
                        ))}
                    </div>
                </div>
            )
        }

        // Default Pretty View (just JsonBlock for now if we don't have a specific renderer)
        return <JsonBlock code={parsedData} />
    }

    return (
        <div className="flex flex-col gap-2 h-full">
            <div className="flex items-center justify-between px-1 h-8">
                <div className="flex items-center gap-2">
                    <Icon className="size-3.5 text-zinc-400" />
                    <h3 className="text-xs font-semibold text-zinc-400 uppercase tracking-wider">{title}</h3>
                </div>
                <div className="flex items-center gap-2">
                    {canToggle && (
                        <Select value={viewMode} onValueChange={(v: any) => setViewMode(v)}>
                            <SelectTrigger className="py-0 text-[10px] px-2 min-w-[70px] bg-white/[0.03] border-white/[0.08]">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="pretty" className="text-xs">Pretty</SelectItem>
                                <SelectItem value="json" className="text-xs">JSON</SelectItem>
                            </SelectContent>
                        </Select>
                    )}
                    {copyValue && <CopyButton text={copyValue} />}
                </div>
            </div>
            <div className="bg-zinc-950/40 rounded-lg border border-white/[0.08] flex-1 min-h-[150px] relative group overflow-hidden">
                <div className="absolute inset-0 overflow-auto scrollbar-thin scrollbar-thumb-white/10 scrollbar-track-transparent">
                    {viewMode === 'pretty' ? renderPretty() : <JsonBlock code={parsedData} />}
                </div>
            </div>
        </div>
    )
}

// --- Views ---

function TraceExecutionSummary({ spans }: { spans: Span[] }) {
    const summary = extractTraceSummary(spans)

    if (!summary) {
        return (
            <div className="flex flex-col items-center justify-center h-64 text-zinc-500 gap-2">
                <Activity className="size-8 opacity-20" />
                <span>No trace summary available</span>
            </div>
        )
    }

    const isError = summary.status === 'ERROR'
    const statusColor = isError ? 'text-rose-400 border-rose-500/20 bg-rose-500/5' : 'text-emerald-400 border-emerald-500/20 bg-emerald-500/5'

    // Try to parse input for better display
    const inputRaw = getAttr(spans[0], 'trace.input') || getAttr(spans[0], 'input')
    const outputRaw = summary.output

    return (
        <div className="space-y-6 pb-10">
            {/* Header */}
            <div className="flex flex-col gap-6 p-1">
                <div className="flex items-start justify-between">
                    <div className="flex items-center gap-4">
                        <div className="flex items-center justify-center size-12 rounded-xl bg-white/[0.03] border border-white/[0.06] text-2xl shadow-sm">
                            <ProviderDisplay isActive={!isError} providerName={summary.provider} />
                        </div>
                        <div>
                            <div className="flex items-center gap-2 mb-1">
                                <h2 className="text-xl font-bold text-white tracking-tight">
                                    {capitalize(summary.provider)}
                                </h2>
                                <Badge variant="outline" className={cn("px-1.5 py-0 text-[10px] uppercase tracking-wider font-semibold", statusColor)}>
                                    {summary.status}
                                </Badge>
                            </div>
                            <p className="text-sm text-zinc-400 font-medium">{summary.model}</p>
                        </div>
                    </div>
                    <div className="text-right">
                        <div className="text-2xl font-mono font-medium text-white tracking-tight">
                            {formatDuration(summary.latency)}
                        </div>
                        <div className="text-xs text-zinc-500 font-medium uppercase tracking-wider mt-0.5">Total Duration</div>
                    </div>
                </div>

                {/* Metrics Bar */}
                <div className="grid grid-cols-2 sm:grid-cols-4 gap-3">
                    <MetricItem
                        icon={Zap}
                        label="Tokens"
                        value={formatTokens(summary.tokens.totalTokens)}
                        subValue={`${formatTokens(summary.tokens.inputTokens)} in / ${formatTokens(summary.tokens.outputTokens)} out`}
                        highlight
                    />
                    <MetricItem
                        icon={DollarSign}
                        label="Cost"
                        value={formatCost(summary.cost)}
                    />
                    <MetricItem
                        icon={Layers}
                        label="Spans"
                        value={spans.length}
                    />
                    <MetricItem
                        icon={Clock}
                        label="Start Time"
                        value={dayjs(spans[0]?.timestamp ? new Date(Number(spans[0].timestamp.seconds) * 1000) : new Date()).format('HH:mm:ss')}
                    />
                </div>
            </div>

            {/* Content Area */}
            <div className="grid grid-cols-1 lg:grid-cols-1 gap-6 h-[500px]">
                <DataViewer
                    title="Input"
                    icon={MessageSquare}
                    data={inputRaw || "No input captured"}
                    copyValue={inputRaw}
                />
                <DataViewer
                    title="Output"
                    icon={Sparkles}
                    data={outputRaw || "No output captured"}
                    copyValue={outputRaw}
                />
            </div>

            {/* Metadata */}
            <Section title="Trace Metadata" icon={Info}>
                <div className="grid grid-cols-1 md:grid-cols-2 gap-x-12 gap-y-1">
                    <PropertyRow label="Trace ID" value={summary.correlationId || 'N/A'} mono copyable />
                    <PropertyRow label="User ID" value={getAttr(spans[0], 'user.id') || getAttr(spans[0], 'trace.user_id') || 'N/A'} mono copyable />
                    <PropertyRow label="Session ID" value={getAttr(spans[0], 'session.id') || getAttr(spans[0], 'trace.session_id') || 'N/A'} mono copyable />
                    <PropertyRow label="Tenant ID" value={getAttr(spans[0], 'tenant.id') || 'N/A'} mono copyable />
                </div>
            </Section>
        </div>
    )
}

function SpanDetailView({ span, allSpans }: { span: Span; allSpans?: Span[] }) {
    // Recursively find all descendant spans
    const getDescendants = (spanId: string): Span[] => {
        const directChildren = allSpans?.filter(s => s.parentSpanId === spanId) || []
        const allDescendants = [...directChildren]
        for (const child of directChildren) {
            allDescendants.push(...getDescendants(child.spanId))
        }
        return allDescendants
    }

    const descendantSpans = getDescendants(span.spanId)

    // Metrics calculation
    const spanInputTokens = getMetric(span, 'llm.tokens.input')
    const spanOutputTokens = getMetric(span, 'llm.tokens.output')
    const spanTotalTokens = getMetric(span, 'llm.tokens.total')
    const spanTotalCost = getMetric(span, 'llm.cost.total')

    const descendantTotalCost = descendantSpans.reduce((sum, child) => sum + getMetric(child, 'llm.cost.total'), 0)
    const descendantInputTokens = descendantSpans.reduce((sum, child) => sum + getMetric(child, 'llm.tokens.input'), 0)
    const descendantOutputTokens = descendantSpans.reduce((sum, child) => sum + getMetric(child, 'llm.tokens.output'), 0)

    const inputTokens = spanInputTokens > 0 ? spanInputTokens : descendantInputTokens
    const outputTokens = spanOutputTokens > 0 ? spanOutputTokens : descendantOutputTokens
    const totalTokens = spanTotalTokens > 0 ? spanTotalTokens : (inputTokens + outputTokens)
    const totalCost = spanTotalCost > 0 ? spanTotalCost : descendantTotalCost

    // Metadata
    const spanModel = getAttr(span, 'model.resolved') || getAttr(span, 'llm.request.model') || getAttr(span, 'llm.response.model')
    const descendantModel = descendantSpans.find(c => getAttr(c, 'llm.request.model') || getAttr(c, 'llm.response.model'))
    const model = spanModel || (descendantModel ? (getAttr(descendantModel, 'llm.request.model') || getAttr(descendantModel, 'llm.response.model')) : null)
    const provider = getAttr(span, 'model.provider') || getAttr(span, 'provider')
    const temp = getMetric(span, 'request.temperature')

    const displayConfig = getSpanDisplayConfig(span)
    const isError = span.statusCode?.toUpperCase() === 'ERROR'
    const statusColor = isError ? 'text-rose-400 border-rose-500/20 bg-rose-500/5' : 'text-emerald-400 border-emerald-500/20 bg-emerald-500/5'

    // Content extraction
    const requestMessages = getAttr(span, 'llm.request.messages')
    const responseChoices = getAttr(span, 'llm.response.choices')
    const inputRaw = requestMessages || getAttr(span, 'input')
    const outputRaw = responseChoices || getAttr(span, 'output')

    return (
        <div className="space-y-6 pb-10">
            {/* Header */}
            <div className="flex flex-col gap-6 p-1">
                <div className="flex items-start justify-between">
                    <div className="flex items-center gap-4">
                        <div className="flex items-center justify-center size-12 rounded-xl bg-white/[0.03] border border-white/[0.06] text-2xl shadow-sm">
                            <ProviderDisplay isActive={!isError} providerName={displayConfig.provider || 'unknown'} />
                        </div>
                        <div>
                            <div className="flex items-center gap-2 mb-1">
                                <h2 className="text-xl font-bold text-white tracking-tight">
                                    {displayConfig.title}
                                </h2>
                                <Badge variant="outline" className={cn("px-1.5 py-0 text-[10px] uppercase tracking-wider font-semibold", statusColor)}>
                                    {span.statusCode}
                                </Badge>
                            </div>
                            <p className="text-sm text-zinc-400 font-medium">{displayConfig.subtitle || span.spanName}</p>
                        </div>
                    </div>
                    <div className="text-right">
                        <div className="text-2xl font-mono font-medium text-white tracking-tight">
                            {formatDuration(span.duration)}
                        </div>
                        <div className="text-xs text-zinc-500 font-medium uppercase tracking-wider mt-0.5">Duration</div>
                    </div>
                </div>

                {/* Metrics Bar */}
                <div className="grid grid-cols-2 sm:grid-cols-2 gap-3">
                    <MetricItem
                        icon={Zap}
                        label="Tokens"
                        value={formatTokens(totalTokens)}
                        subValue={inputTokens ? `${formatTokens(inputTokens)} in / ${formatTokens(outputTokens)} out` : undefined}
                        highlight
                    />
                    <MetricItem
                        icon={DollarSign}
                        label="Cost"
                        value={formatCost(totalCost)}
                    />
                    <MetricItem
                        icon={Server}
                        label="Model"
                        value={model || 'N/A'}
                    />
                    <MetricItem
                        icon={Network}
                        label="Provider"
                        value={provider ? capitalize(provider) : 'N/A'}
                    />
                </div>
            </div>

            {/* Tabs */}
            <Tabs defaultValue="io" className="w-full">
                <TabsList className="w-full justify-start border-b border-white/[0.06] bg-transparent p-0 h-auto rounded-none gap-6 mb-6">
                    <TabsTrigger
                        value="io"
                        className="rounded-none border-b-2 border-transparent px-0 py-2 text-sm font-medium text-zinc-500 data-[state=active]:border-emerald-500 data-[state=active]:text-emerald-400 data-[state=active]:bg-transparent transition-all"
                    >
                        Input / Output
                    </TabsTrigger>
                    <TabsTrigger
                        value="config"
                        className="rounded-none border-b-2 border-transparent px-0 py-2 text-sm font-medium text-zinc-500 data-[state=active]:border-emerald-500 data-[state=active]:text-emerald-400 data-[state=active]:bg-transparent transition-all"
                    >
                        Configuration
                    </TabsTrigger>
                    <TabsTrigger
                        value="metadata"
                        className="rounded-none border-b-2 border-transparent px-0 py-2 text-sm font-medium text-zinc-500 data-[state=active]:border-emerald-500 data-[state=active]:text-emerald-400 data-[state=active]:bg-transparent transition-all"
                    >
                        Metadata
                    </TabsTrigger>
                </TabsList>

                <TabsContent value="io" className="space-y-6">
                    <div className="grid grid-cols-1 gap-6">
                        <DataViewer
                            title="Input"
                            icon={MessageSquare}
                            data={inputRaw || "No input available"}
                            copyValue={inputRaw}
                        />
                        <DataViewer
                            title="Output"
                            icon={Sparkles}
                            data={outputRaw || "No output available"}
                            copyValue={outputRaw}
                        />
                    </div>
                </TabsContent>

                <TabsContent value="config" className="space-y-4">
                    <Section title="Model Configuration" icon={Target}>
                        <PropertyRow label="Requested Model" value={getAttr(span, 'model.requested')} mono />
                        <PropertyRow label="Resolved Model" value={getAttr(span, 'model.resolved')} mono />
                        <PropertyRow label="Provider" value={getAttr(span, 'model.provider')} />
                        <PropertyRow label="Temperature" value={temp || 'N/A'} mono />
                        <PropertyRow label="Max Tokens" value={getMetric(span, 'request.max_tokens') || 'N/A'} mono />
                    </Section>

                    <Section title="Execution" icon={Activity}>
                        <PropertyRow label="Span ID" value={span.spanId} mono copyable />
                        <PropertyRow label="Parent Span ID" value={span.parentSpanId || 'Root'} mono copyable />
                        <PropertyRow label="Start Time" value={formatTimestamp(span.timestamp)} mono />
                        <PropertyRow label="Duration" value={formatDuration(span.duration)} mono />
                        <PropertyRow label="Status Code" value={span.statusCode} />
                        <PropertyRow label="Status Message" value={span.statusMessage} />
                    </Section>

                    <JsonSection
                        title="Model Parameters"
                        data={getAttr(span, 'llm.request.model_parameters')}
                        icon={Target}
                    />
                </TabsContent>

                <TabsContent value="metadata">
                    <Section title="All Attributes" icon={FileText}>
                        <div className="space-y-0">
                            {Object.entries(span.spanAttributes || {}).map(([k, v]) => (
                                <PropertyRow key={k} label={k} value={safeToString(v)} mono copyable />
                            ))}
                        </div>
                    </Section>
                </TabsContent>
            </Tabs>
        </div>
    )
}

export function TraceOverview({ trace, selectedSpan, allSpans }: TraceOverviewProps) {
    if (selectedSpan) {
        return (
            <div className="w-full px-6 py-4">
                <SpanDetailView key={selectedSpan.spanId} span={selectedSpan} allSpans={allSpans} />
            </div>
        )
    }

    // When no span is selected, show the trace execution summary
    // We need to filter spans to find the relevant ones for the summary if needed,
    // but TraceExecutionSummary handles extraction from the full list.
    return (
        <div className="w-full px-6 py-4">
            <TraceExecutionSummary spans={allSpans || []} />
        </div>
    )
}
