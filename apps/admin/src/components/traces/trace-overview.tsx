import { ui } from '@everstack/ui'
import { JsonBlock } from '@everstack/ui/components'
import type { Trace, Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import dayjs from 'dayjs'
import { useState } from 'react'
import {
    Activity, DollarSign, Zap,
    Server, MessageSquare, Sparkles,
    Target, Network, Info, Layers,
    Clock, Copy, Check,
    Database, Shield, Code, CheckCircle2, ExternalLink, ArrowLeft,
} from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { getAttr } from '@/utils/traces-common'
import { getSpanDisplayConfig } from '@/utils/span-title-name-map'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { extractTraceSummary } from '@/utils/trace-summary'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { Route } from '@/routes/observability/traces'

import { ProviderDisplay } from '../providers/provider-icon'
import { JsonViewer } from '@/ui/json-viewer'
import Markdown from 'react-markdown'

const { Badge, Tabs, TabsContent, TabsList, TabsTrigger, Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Accordion, AccordionContent, AccordionItem, AccordionTrigger, TooltipProvider, Tooltip } = ui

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

// Helper to extract text from a content part (handles {type, text} format)
function extractTextFromContentPart(part: any): string {
    if (typeof part === 'string') return part
    if (part.text) return part.text
    if (part.value) return part.value
    if (part.content && typeof part.content === 'string') return part.content
    return ''
}

// Helper to extract text content from various data structures
function extractFormattedContent(data: any): { role?: string; text: string }[] {
    if (!data) return []

    let parsed = data
    if (typeof data === 'string') {
        try {
            parsed = JSON.parse(data)
        } catch {
            // Plain text, return as-is
            return [{ text: data }]
        }
    }

    // Handle array of content parts directly (e.g., [{"type":"text","text":"..."}])
    if (Array.isArray(parsed)) {
        // Check if this is an array of content parts (has type/text structure)
        const isContentPartsArray = parsed.every((item: any) =>
            typeof item === 'object' && (item.type || item.text)
        )

        if (isContentPartsArray) {
            const texts = parsed
                .map((part: any) => extractTextFromContentPart(part))
                .filter(Boolean)
            if (texts.length > 0) {
                return [{ text: texts.join('\n') }]
            }
        }

        // Handle array of messages (chat format with role/content)
        return parsed.flatMap((msg: any) => {
            if (typeof msg === 'string') return [{ text: msg }]

            // Handle nested message structure (e.g., { index: 0, message: { role, content } })
            if (msg.message !== undefined) {
                const innerMsg = msg.message
                if (typeof innerMsg.content === 'string') {
                    return [{ role: innerMsg.role, text: innerMsg.content }]
                }
                if (Array.isArray(innerMsg.content)) {
                    const texts = innerMsg.content
                        .map((c: any) => extractTextFromContentPart(c))
                        .filter(Boolean)
                    if (texts.length > 0) {
                        return [{ role: innerMsg.role, text: texts.join('\n') }]
                    }
                }
            }

            // Message with content field
            if (msg.content !== undefined) {
                if (typeof msg.content === 'string') {
                    return [{ role: msg.role, text: msg.content }]
                }
                if (Array.isArray(msg.content)) {
                    const texts = msg.content
                        .map((c: any) => extractTextFromContentPart(c))
                        .filter(Boolean)
                    if (texts.length > 0) {
                        return [{ role: msg.role, text: texts.join('\n') }]
                    }
                }
            }

            // Direct text field
            if (msg.text) return [{ text: msg.text }]

            return []
        }).filter((item: any) => item.text)
    }

    // Handle single message object
    if (typeof parsed === 'object' && parsed !== null) {
        // Content field (string or array)
        if (parsed.content !== undefined) {
            if (typeof parsed.content === 'string') {
                return [{ role: parsed.role, text: parsed.content }]
            }
            if (Array.isArray(parsed.content)) {
                const texts = parsed.content
                    .map((c: any) => extractTextFromContentPart(c))
                    .filter(Boolean)
                if (texts.length > 0) {
                    return [{ role: parsed.role, text: texts.join('\n') }]
                }
            }
        }

        // Direct text field
        if (parsed.text) return [{ text: parsed.text }]

        // Message field
        if (parsed.message) {
            if (typeof parsed.message === 'string') return [{ text: parsed.message }]
            if (parsed.message.content) return [{ role: parsed.message.role, text: parsed.message.content }]
        }

        // OpenAI completion response format
        if (parsed.choices && Array.isArray(parsed.choices)) {
            return parsed.choices.flatMap((choice: any) => {
                if (choice.message?.content) {
                    if (typeof choice.message.content === 'string') {
                        return [{ role: choice.message.role, text: choice.message.content }]
                    }
                    if (Array.isArray(choice.message.content)) {
                        const texts = choice.message.content
                            .map((c: any) => extractTextFromContentPart(c))
                            .filter(Boolean)
                        if (texts.length > 0) {
                            return [{ role: choice.message.role, text: texts.join('\n') }]
                        }
                    }
                }
                if (choice.text) return [{ text: choice.text }]
                if (choice.delta?.content) return [{ role: choice.delta.role, text: choice.delta.content }]
                return []
            }).filter((item: any) => item.text)
        }
    }

    // Fallback: return as plain text
    return [{ text: typeof parsed === 'string' ? parsed : JSON.stringify(parsed, null, 2) }]
}

function IOViewer({ title, icon: Icon, rawData, formattedText, viewMode }: {
    title: string
    icon: any
    rawData: any
    formattedText?: string
    viewMode: 'formatted' | 'json'
}) {
    // For formatted view, use pre-extracted text or extract from raw data
    const formattedContent = formattedText
        ? [{ text: formattedText }]
        : extractFormattedContent(rawData)
    const hasContent = formattedContent.length > 0 && formattedContent.some(c => c.text)
    const role = formattedContent.find(c => c.role)?.role
    const roleColor = role === 'user' ? 'text-sky-400 border-sky-500/20 bg-sky-500/5' : role === 'assistant' ? 'text-emerald-400 border-emerald-500/20 bg-emerald-500/5' : 'text-zinc-400 border-zinc-500/20 bg-zinc-500/5'

    let parsedJson = rawData
    if (typeof rawData === 'string') {
        try {
            parsedJson = JSON.parse(rawData)
        } catch {
            // keep as string
        }
    }

    const renderFormatted = () => {
        if (!hasContent) {
            return <span className="text-xs text-zinc-500">No content captured</span>
        }

        return (
            <div className="space-y-3 h-full w-full">
                {formattedContent.map((item, idx) => (
                    <div key={idx}>
                        <div className="text-xs prose prose-sm w-full max-w-none prose-invert prose-p:m-0 prose-strong:text-brand-main-50 text-brand-main-50">
                            <Markdown>{item.text}</Markdown>
                        </div>
                    </div>
                ))}
            </div>
        )
    }

    const renderJson = () => {
        if (!rawData) {
            return <span className="text-xs text-zinc-500">No data captured</span>
        }

        // If it's an object, use JsonViewer for interactive display
        if (typeof parsedJson === 'object' && parsedJson !== null) {
            return <JsonViewer data={parsedJson} />
        }

        // Fallback for non-object data
        return (
            <pre className="text-xs prose font-mono text-zinc-300 whitespace-pre-wrap break-all">
                {String(rawData)}
            </pre>
        )
    }

    return (
        <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
            <div className="flex items-center gap-2 ">
                <Icon className="h-4 w-4 text-brand-main-200" />
                <span className="font-medium text-sm text-zinc-200">{title}</span>
                {role && (
                    <Badge variant="outline" className={cn(
                        "text-[10px] uppercase tracking-wider px-1.5 py-0",
                        roleColor
                    )}>
                        {role}
                    </Badge>
                )}
            </div>
            <div className="rounded-md py-2 overflow-auto">
                {viewMode === 'formatted' ? renderFormatted() : renderJson()}
            </div>
        </div>
    )
}

// --- Views ---

function TraceExecutionSummary({ spans }: { spans: Span[] }) {
    const summary = extractTraceSummary(spans)
    const [ioViewMode, setIoViewMode] = useState<'formatted' | 'json'>('formatted')
    const navigate = Route.useNavigate()

    if (!summary) {
        return (
            <div className="flex flex-col items-center justify-center h-64 text-zinc-500 gap-2">
                <Activity className="size-8 opacity-20" />
                <span className="text-xs">No trace summary available</span>
            </div>
        )
    }

    const isError = summary.status === 'ERROR'

    // Find primary span for output extraction
    const primarySpan = spans.find(span =>
        span.spanName.startsWith('provider.') ||
        getAttr(span, 'observation.type') === 'GENERATION'
    ) || spans[0]

    // Get raw data for JSON view
    const inputRaw = getAttr(spans[0], 'trace.input') || getAttr(spans[0], 'input')
    const outputRawJson = getAttr(primarySpan, 'llm.response.choices') ||
        getAttr(primarySpan, 'trace.output') ||
        getAttr(primarySpan, 'output')

    // Get formatted text from summary
    const outputFormatted = summary.output

    return (
        <TooltipProvider>
            <div className="w-full overflow-hidden flex flex-col h-full scrollbar-macos">
                {/* Header */}
                <div className="shrink-0 border-b border-brand-main-500 px-3.5">
                    <div className="flex items-start justify-between">
                        <div className="flex items-center gap-3">
                            <div className="flex items-center justify-center size-10 rounded-lg bg-brand-main-600 border border-brand-main-500">
                                <ProviderDisplay isActive={!isError} providerName={summary.provider} />
                            </div>
                            <div>
                                <h2 className="text-lg font-semibold text-white flex items-center">

                                    {capitalize(summary.provider)}
                                </h2>
                                <p className="text-xs text-zinc-400 font-mono">{summary.model}</p>
                            </div>
                        </div>
                        <div className="flex gap-2">
                            <Badge variant={isError ? "destructive" : "default"} className="gap-1">
                                <CheckCircle2 className="h-3 w-3" />
                                {summary.status}
                            </Badge>
                        </div>
                    </div>

                    <div className="grid grid-cols-4 gap-4 p-3 my-3 bg-brand-main-600/10 rounded-lg border border-brand-main-500">
                        <div>
                            <p className="text-xs text-zinc-400">Duration</p>
                            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                                <Clock className="h-3.5 w-3.5 text-brand-main-200" />
                                {formatDuration(summary.latency)}
                            </p>
                        </div>
                        <div>
                            <p className="text-xs text-zinc-400">Total Tokens</p>
                            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                                <Zap className="h-3.5 w-3.5 text-brand-main-200" />
                                {formatTokens(summary.tokens.totalTokens)}
                            </p>
                        </div>
                        <div>
                            <p className="text-xs text-zinc-400">Cost</p>
                            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                                <DollarSign className="h-3.5 w-3.5 text-brand-main-200" />
                                {formatCost(summary.cost)}
                            </p>
                        </div>
                        <div>
                            <p className="text-xs text-zinc-400">Spans</p>
                            <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                                <Layers className="h-3.5 w-3.5 text-brand-main-200" />
                                {spans.length}
                            </p>
                        </div>
                    </div>
                </div>

                {/* Tabs */}
                <Tabs defaultValue="io" className="flex-1 flex flex-col overflow-hidden">
                    <div className="flex items-center justify-between px-3 border-b border-brand-main-500 py-0.5">
                        <TabsList className="bg-transparent p-1 rounded gap-2">
                            <TabsTrigger className='rounded' value="io">Overview</TabsTrigger>
                            <TabsTrigger className='rounded' value="metadata">Metadata</TabsTrigger>
                            <TabsTrigger className='rounded' value="tokens">Token Details</TabsTrigger>
                        </TabsList>

                        {/* Formatted / JSON toggle */}
                        <div className="flex items-center rounded bg-brand-main-700 p-1">
                            <button
                                type="button"
                                onClick={() => setIoViewMode('formatted')}
                                className={cn(
                                    "px-2 py-1.5 text-xs font-medium rounded transition-colors",
                                    ioViewMode === 'formatted'
                                        ? "bg-brand-main-500 text-white"
                                        : "text-zinc-400 hover:text-zinc-200"
                                )}
                            >
                                Formatted
                            </button>
                            <button
                                type="button"
                                onClick={() => setIoViewMode('json')}
                                className={cn(
                                    "px-2 py-1.5 text-xs font-medium rounded transition-colors",
                                    ioViewMode === 'json'
                                        ? "bg-brand-main-500 text-white"
                                        : "text-zinc-400 hover:text-zinc-200"
                                )}
                            >
                                JSON
                            </button>
                        </div>
                    </div>

                    <div className="flex-1 overflow-hidden">
                        <TabsContent value="io" className="m-0 h-full overflow-hidden">
                            <div className="px-3 h-full overflow-auto space-y-2">
                                <IOViewer
                                    title="Input"
                                    icon={MessageSquare}
                                    rawData={inputRaw}
                                    viewMode={ioViewMode}
                                />
                                <IOViewer
                                    title="Output"
                                    icon={Sparkles}
                                    rawData={outputRawJson}
                                    viewMode={ioViewMode}
                                />
                            </div>
                        </TabsContent>

                        <TabsContent value="metadata" className="m-0 h-full overflow-auto">
                            <div className="px-3">
                                <div className="bg-brand-main-600/10 rounded-md p-2 border border-brand-main-500">
                                    <div className="flex items-center gap-2">
                                        <Info className="h-4 w-4 text-brand-main-200" />
                                        <span className="font-medium text-sm text-zinc-200">Trace Information</span>
                                    </div>
                                    <div className="space-y-0">
                                        <AttributeRow label="Log ID" value={summary.correlationId || 'N/A'}>
                                            <Tooltip content="View Log">
                                                <Button variant="ghost" size="icon" className='p-0.5 size-6 hover:bg-brand-main-600 cursor-pointer' onClick={() => {
                                                    navigate({
                                                        to: '/observability/logs',
                                                        search: (prev) => ({
                                                            ...prev,
                                                            log: summary.correlationId
                                                        })
                                                    })
                                                }}>
                                                    <ExternalLink size={10} className=" size-3" />
                                                </Button>
                                            </Tooltip>
                                        </AttributeRow>
                                        <AttributeRow label="User ID" value={getAttr(spans[0], 'user.id') || getAttr(spans[0], 'trace.user_id') || 'N/A'} />
                                        <AttributeRow label="Session ID" value={getAttr(spans[0], 'session.id') || getAttr(spans[0], 'trace.session_id') || 'N/A'} />
                                        <AttributeRow label="Tenant ID" value={getAttr(spans[0], 'tenant.id') || 'N/A'} />
                                        <AttributeRow label="Start Time" value={dayjs(spans[0]?.timestamp ? new Date(Number(spans[0].timestamp.seconds) * 1000) : new Date()).format('MMM D, YYYY HH:mm:ss.SSS')} />
                                    </div>
                                </div>
                            </div>
                        </TabsContent>

                        <TabsContent value="tokens" className="m-0 h-full overflow-aut">
                            <div className="px-3">
                                <div className="grid grid-cols-4 gap-2">
                                    <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                                        <span className="text-xs text-zinc-400">Input Tokens</span>
                                        <p className="text-lg font-mono text-zinc-200">{formatTokens(summary.tokens.inputTokens)}</p>
                                    </div>
                                    <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                                        <span className="text-xs text-zinc-400">Output Tokens</span>
                                        <p className="text-lg font-mono text-zinc-200">{formatTokens(summary.tokens.outputTokens)}</p>
                                    </div>
                                    <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                                        <span className="text-xs text-zinc-400">Total Tokens</span>
                                        <p className="text-lg font-mono text-zinc-200">{formatTokens(summary.tokens.totalTokens)}</p>
                                    </div>
                                    <div className="bg-brand-main-600/20 rounded-md px-4 py-2 border border-brand-main-500">
                                        <span className="text-xs text-zinc-400">Estimated Cost</span>
                                        <p className="text-lg font-mono text-zinc-200 mt-1">{formatCost(summary.cost)}</p>
                                    </div>
                                </div>
                            </div>
                        </TabsContent>
                    </div>
                </Tabs>
            </div>
        </TooltipProvider>
    )
}

// Helper to group attributes by prefix
function groupSpanAttributes(attributes: Record<string, any>) {
    const groups: Record<string, Record<string, any>> = {
        cache: {},
        model: {},
        request: {},
        response: {},
        llm: {},
        cost: {},
        performance: {},
        normalization: {},
        resolution: {},
        business: {},
        http: {},
        ratelimit: {},
        validation: {},
        other: {},
    }

    Object.entries(attributes || {}).forEach(([key, value]) => {
        const prefix = key.split('.')[0]
        if (groups[prefix]) {
            groups[prefix][key] = value
        } else {
            groups.other[key] = value
        }
    })

    return groups
}

const groupIcons: Record<string, any> = {
    cache: Database,
    model: Layers,
    request: Code,
    response: Server,
    llm: Activity,
    cost: DollarSign,
    performance: Zap,
    normalization: Target,
    resolution: Network,
    business: Activity,
    http: Network,
    ratelimit: Shield,
    validation: CheckCircle2,
    other: Code,
}

function AttributeRow({ label, value, onClick, children }: { label: string; value: string, onClick?: () => void, children?: React.ReactNode }) {
    const isJson = value.startsWith("{") || value.startsWith("[");

    return (
        <div className="flex items-center justify-between gap-2 py-2 border-b border-brand-main-500 last:border-0" onClick={onClick}>
            <span className="text-xs font-medium text-zinc-400 shrink-0">{label}</span>
            {isJson ? (
                <pre className="text-xs font-mono text-zinc-200 bg-brand-main-600/20 p-2 rounded overflow-x-auto whitespace-pre-wrap break-all text-right flex-1 min-w-0">
                    {JSON.stringify(JSON.parse(value), null, 2)}
                </pre>
            ) : (
                <span className="text-xs font-mono whitespace-pre-wrap text-zinc-200 break-all text-right flex-1 min-w-0">{value}</span>
            )}
            {children}
        </div>
    )
}

function MetricsCard({
    title,
    icon: Icon,
    metrics,
}: {
    title: string;
    icon: React.ElementType;
    metrics: Record<string, unknown>;
}) {
    return (
        <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
            <div className="flex items-center gap-2 mb-3">
                <Icon className="h-4 w-4 text-brand-main-200" />
                <span className="font-medium text-sm text-zinc-200">{title}</span>
            </div>
            <div className="space-y-2">
                {Object.entries(metrics).map(([key, value]) => (
                    <div key={key} className="flex justify-between items-center">
                        <span className="text-xs text-zinc-400">{key}</span>
                        <span className="text-xs font-mono text-zinc-200">
                            {typeof value === "boolean" ? (value ? "Yes" : "No") : String(value)}
                        </span>
                    </div>
                ))}
            </div>
        </div>
    )
}

function SpanDetailView({ span }: { span: Span }) {
    const navigate = Route.useNavigate()

    const displayConfig = getSpanDisplayConfig(span)
    const isCached = getAttr(span, 'cache.hit') === 'true'

    // Group attributes
    const groupedAttributes = groupSpanAttributes(span.spanAttributes)

    // Extract events from span (will be available after proto regeneration)
    // For now, cast to any to access the events field that may exist
    const spanAny = span as any
    const events: Array<{ name: string; timestamp: any; attributes?: Record<string, any> }> =
        spanAny.events?.map((e: any) => ({
            name: e.name,
            timestamp: e.timestamp,
            attributes: e.attributes
        })) || []

    const handleBackToSummary = () => {
        navigate({
            search: (prev) => ({
                ...prev,
                span: undefined
            })
        })
    }

    return (
        <div className="w-full overflow-hidden flex flex-col h-full">
            {/* Header */}
            <div className="shrink-0 border-b border-brand-main-500/20 pb-4 p-6">
                <div className="flex items-start justify-between">
                    <div className="flex items-center gap-3">
                        <Button
                            variant="ghost"
                            size="icon"
                            onClick={handleBackToSummary}
                            className="h-8 w-8 hover:bg-brand-main-600"
                            title="Back to Summary"
                        >
                            <ArrowLeft className="h-4 w-4" />
                        </Button>
                        <div>
                            <h2 className="text-xl font-semibold text-white flex items-center gap-2">
                                <div className="h-2.5 w-2.5 rounded-full bg-brand-main-500" />
                                {displayConfig.title}
                            </h2>
                            <p className="text-sm text-zinc-400 mt-1 font-mono">
                                {span.serviceName} • {span.spanKind}
                            </p>
                        </div>
                    </div>
                    <div className="flex gap-2">
                        <Badge variant={span.statusCode === "Ok" ? "default" : "destructive"} className="gap-1">
                            <CheckCircle2 className="h-3 w-3" />
                            {span.statusCode}
                        </Badge>
                        {isCached && (
                            <Badge variant="secondary" className="gap-1">
                                <Zap className="h-3 w-3" />
                                Cached
                            </Badge>
                        )}
                    </div>
                </div>

                <div className="grid grid-cols-3 gap-4 mt-4 p-3 bg-brand-main-600/10 rounded-lg border border-brand-main-500/20">
                    <div>
                        <p className="text-xs text-zinc-400">Duration</p>
                        <p className="text-sm font-mono text-zinc-200 flex items-center gap-1">
                            <Clock className="h-3.5 w-3.5 text-brand-main-200" />
                            {formatDuration(span.duration)}
                        </p>
                    </div>
                    <div>
                        <p className="text-xs text-zinc-400">Trace ID</p>
                        <p className="text-sm font-mono text-zinc-200 truncate">{span.traceId.slice(0, 16)}...</p>
                    </div>
                    <div>
                        <p className="text-xs text-zinc-400">Span ID</p>
                        <p className="text-sm font-mono text-zinc-200">{span.spanId}</p>
                    </div>
                </div>
            </div>

            {/* Tabs */}
            <Tabs defaultValue="attributes" className="flex-1 flex flex-col overflow-hidden">
                <TabsList className="grid grid-cols-4 shrink-0 bg-brand-main-600 mx-6 mt-4">
                    <TabsTrigger value="attributes">Attributes</TabsTrigger>
                    <TabsTrigger value="events">Events</TabsTrigger>
                    <TabsTrigger value="metrics">Metrics</TabsTrigger>
                    <TabsTrigger value="resources">Resources</TabsTrigger>
                </TabsList>

                <div className="flex-1 overflow-hidden mt-4">
                    <TabsContent value="attributes" className="m-0 h-full overflow-hidden">
                        <div className="px-6 h-full overflow-auto">
                            <Accordion type="multiple" defaultValue={["cache", "model", "request", "response"]} className="space-y-2">
                                {Object.entries(groupedAttributes).map(([group, attrs]) => {
                                    if (Object.keys(attrs).length === 0) return null
                                    const Icon = groupIcons[group] || Code
                                    return (
                                        <AccordionItem key={group} value={group} className="border border-brand-main-500 rounded-lg px-4 bg-brand-main-600/10">
                                            <AccordionTrigger className="hover:no-underline py-3">
                                                <div className="flex items-center gap-2">
                                                    <Icon className="h-4 w-4 text-brand-main-200" />
                                                    <span className="font-medium capitalize text-zinc-200">{group}</span>
                                                    <Badge variant="outline" className="ml-2 text-xs text-zinc-400 border-brand-main-500">
                                                        {Object.keys(attrs).length}
                                                    </Badge>
                                                </div>
                                            </AccordionTrigger>
                                            <AccordionContent>
                                                <div className="space-y-0">
                                                    {Object.entries(attrs).map(([key, value]) => (
                                                        <AttributeRow key={key} label={key} value={value} />
                                                    ))}
                                                </div>
                                            </AccordionContent>
                                        </AccordionItem>
                                    )
                                })}
                            </Accordion>
                        </div>
                    </TabsContent>

                    <TabsContent value="events" className="m-0 pb-6 h-full overflow-auto">
                        <div className="px-6">
                            {events.length > 0 ? (
                                <div className="space-y-3">
                                    {events.map((event: { name: string; timestamp: any; attributes?: Record<string, any> }, index: number) => (
                                        <div
                                            key={index}
                                            className="relative pl-6 pb-4 border-l-2 border-brand-main-500 last:border-0"
                                        >
                                            <div className="absolute left-[-5px] top-0 w-2.5 h-2.5 rounded-full bg-brand-main-500" />
                                            <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
                                                <div className="flex items-center justify-between mb-2">
                                                    <span className="font-medium text-xs text-zinc-200">{event.name}</span>
                                                    <span className="text-xs font-mono text-zinc-400">
                                                        {formatTimestamp(event.timestamp).split("T")[1]}
                                                    </span>
                                                </div>
                                                <div className="space-y-1">
                                                    {event.attributes && Object.entries(event.attributes).map(([key, value]) => (
                                                        <div key={key} className="flex justify-between items-center">
                                                            <span className="text-xs text-zinc-400">{key}</span>
                                                            <span className="text-xs font-mono text-zinc-200">{value}</span>
                                                        </div>
                                                    ))}
                                                </div>
                                            </div>
                                        </div>
                                    ))}
                                </div>
                            ) : (
                                <div className="flex flex-col items-center justify-center h-32 text-zinc-500 gap-2">
                                    <Activity className="size-8 opacity-20" />
                                    <span className="text-xs">No events recorded</span>
                                </div>
                            )}
                        </div>
                    </TabsContent>

                    <TabsContent value="metrics" className="m-0 pb-6 h-full overflow-auto">
                        <div className="px-6">
                            <div className="grid gap-4">
                                {groupedAttributes.performance && Object.keys(groupedAttributes.performance).length > 0 && (
                                    <MetricsCard
                                        title="Performance Metrics"
                                        icon={Zap}
                                        metrics={groupedAttributes.performance}
                                    />
                                )}
                                {groupedAttributes.business && Object.keys(groupedAttributes.business).length > 0 && (
                                    <MetricsCard
                                        title="Business Metrics"
                                        icon={DollarSign}
                                        metrics={groupedAttributes.business}
                                    />
                                )}
                                {groupedAttributes.cost && Object.keys(groupedAttributes.cost).length > 0 && (
                                    <MetricsCard
                                        title="Cost Metrics"
                                        icon={DollarSign}
                                        metrics={groupedAttributes.cost}
                                    />
                                )}
                                {groupedAttributes.validation && Object.keys(groupedAttributes.validation).length > 0 && (
                                    <MetricsCard
                                        title="Validation Metrics"
                                        icon={Shield}
                                        metrics={groupedAttributes.validation}
                                    />
                                )}
                            </div>
                        </div>
                    </TabsContent>

                    <TabsContent value="resources" className="m-0 pb-6 h-full overflow-auto">
                        <div className="px-6 space-y-4">
                            <div className="space-y-0 bg-brand-main-600/10 rounded-lg p-4 border border-brand-main-500"></div>
                            {Object.entries(span.resourceAttributes || {}).map(([key, value]) => (
                                <AttributeRow key={key} label={key} value={safeToString(value)} />
                            ))}
                        </div>

                        <div className="grid grid-cols-2 gap-4">
                            <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
                                <span className="text-xs text-zinc-400">Span ID</span>
                                <p className="text-sm font-mono text-zinc-200 mt-1 truncate">{span.spanId}</p>
                            </div>
                            <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
                                <span className="text-xs text-zinc-400">Parent Span ID</span>
                                <p className="text-sm font-mono text-zinc-200 mt-1 truncate">{span.parentSpanId || "—"}</p>
                            </div>
                            <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
                                <span className="text-xs text-zinc-400">Service Name</span>
                                <p className="text-sm font-mono text-zinc-200 mt-1">{span.serviceName}</p>
                            </div>
                            <div className="bg-brand-main-600/20 rounded-lg p-4 border border-brand-main-500">
                                <span className="text-xs text-zinc-400">Span Kind</span>
                                <p className="text-sm font-mono text-zinc-200 mt-1">{span.spanKind}</p>
                            </div>
                        </div>
                    </TabsContent>
                </div>
            </Tabs>
        </div>
    )
}

export function TraceOverview({ selectedSpan, allSpans }: TraceOverviewProps) {
    if (selectedSpan) {
        return <SpanDetailView key={selectedSpan.spanId} span={selectedSpan} />
    }

    // When no span is selected, show the trace execution summary
    // We need to filter spans to find the relevant ones for the summary if needed,
    // but TraceExecutionSummary handles extraction from the full list.
    return <TraceExecutionSummary spans={allSpans || []} />
}
