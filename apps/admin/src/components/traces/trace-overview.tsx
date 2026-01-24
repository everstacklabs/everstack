import { Route } from '@/routes/observability/traces'
import { getSpanDisplayConfig } from '@/utils/span-title-name-map'
import { extractTraceSummary } from '@/utils/trace-summary'
import { getAttr } from '@/utils/traces-common'
import type { Span, Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { ui } from '@everstack/ui'
import { capitalize } from '@everstack/utils/functions/capitalize'
import { cn } from '@everstack/utils/functions/cn'
import dayjs from 'dayjs'
import {
    Activity,
    ArrowLeft,
    CheckCircle2,
    Clock,
    Code,
    Database,
    DollarSign,
    ExternalLink,
    Info, Layers,
    MessageSquare,
    Network,
    Server,
    Shield,
    Sparkles,
    Target,
    Zap,
    AlertCircle,
    AlertTriangle,
    Play,
    Square,
    ChevronDown,
    ChevronRight
} from 'lucide-react'
import { useState } from 'react'

import { JsonViewer } from '@/ui/json-viewer'
import Markdown from 'react-markdown'
import { ProviderDisplay } from '../providers/provider-icon'
import {
    formatDuration,
    formatCost,
    formatTokens,
    parseTokenCount,
    safeJsonParse,
    calculatePercentage,
    safeBigIntToNumber
} from '@/utils/trace-formatters'
import { AttributeDisplay } from './attribute-display'
import {
    groupAttributes as groupAttributesByPrefix,
    getGroupDescription,
    sortAttributeKeys
} from '@/utils/attribute-formatter'

const { Badge, Tabs, TabsContent, TabsList, TabsTrigger, Button, Accordion, AccordionContent, AccordionItem, AccordionTrigger, TooltipProvider, Tooltip } = ui

interface TraceOverviewProps {
    trace: Trace
    selectedSpan?: Span
    allSpans?: Span[]
}

// --- Formatters ---

function timestampToMs(timestamp: any): number {
    if (!timestamp) return 0
    if (timestamp.seconds !== undefined) {
        const seconds = typeof timestamp.seconds === 'bigint' ? safeBigIntToNumber(timestamp.seconds) : Number(timestamp.seconds || 0)
        const nanos = typeof timestamp.nanos === 'bigint' ? safeBigIntToNumber(timestamp.nanos) : Number(timestamp.nanos || 0)
        return seconds * 1000 + nanos / 1_000_000
    }
    // Fallback for other timestamp formats
    if (timestamp instanceof Date) {
        return timestamp.getTime()
    }
    if (typeof timestamp === 'number') {
        return timestamp
    }
    return new Date(timestamp).getTime()
}

function formatTimestamp(timestamp: any): string {
    if (!timestamp) return 'N/A'
    // Handle protobuf Timestamp with seconds property
    if (timestamp.seconds !== undefined) {
        const seconds = typeof timestamp.seconds === 'bigint' ? safeBigIntToNumber(timestamp.seconds) : Number(timestamp.seconds || 0)
        const date = new Date(seconds * 1000)
        return dayjs(date).format('MMM D, HH:mm:ss.SSS')
    }
    // Fallback for Date objects or other formats
    if (timestamp instanceof Date) {
        return dayjs(timestamp).format('MMM D, HH:mm:ss.SSS')
    }
    // Try to parse as date string or number
    return dayjs(timestamp).format('MMM D, HH:mm:ss.SSS')
}

function safeToString(value: any): string {
    if (value === null || value === undefined) return ''
    if (typeof value === 'string') return value
    if (typeof value === 'number' || typeof value === 'boolean') return String(value)
    if (typeof value === 'object') return JSON.stringify(value)
    return String(value)
}

// --- Components ---

// Token breakdown visualization component
function TokenBreakdownSection({ spans, inputTokens, outputTokens }: { spans: Span[], inputTokens: number, outputTokens: number }) {
    // Use the aggregated token counts passed from parent (from summary)
    const totalInput = inputTokens
    const totalOutput = outputTokens
    const totalTokens = totalInput + totalOutput

    // Find the provider span for detailed breakdown data
    const providerSpan = spans.find(span =>
        span.spanName.startsWith('provider.') ||
        getAttr(span, 'observation.type') === 'GENERATION'
    )

    // Get token breakdown attributes from provider span
    const cachedTokens = providerSpan ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.cached')) : 0
    const reasoningTokens = providerSpan ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.reasoning')) : 0
    const audioTokens = providerSpan ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.audio')) : 0
    const textTokens = providerSpan ? parseTokenCount(getAttr(providerSpan, 'llm.tokens.text')) : 0

    // Get detailed breakdown JSON
    const promptDetailsRaw = providerSpan ? getAttr(providerSpan, 'llm.tokens.prompt_details') : null
    const completionDetailsRaw = providerSpan ? getAttr(providerSpan, 'llm.tokens.completion_details') : null
    const perMessageTokensRaw = providerSpan ? getAttr(providerSpan, 'llm.tokens.per_message') : null

    // Parse JSON data
    const promptDetails = safeJsonParse<any>(promptDetailsRaw, null)
    const completionDetails = safeJsonParse<any>(completionDetailsRaw, null)
    const perMessageTokens = safeJsonParse<number[]>(perMessageTokensRaw, [])

    const hasDetailedBreakdown = cachedTokens > 0 || reasoningTokens > 0 || audioTokens > 0 || textTokens > 0 ||
        promptDetails || completionDetails || perMessageTokens.length > 0

    // Get model info to show appropriate message
    const model = providerSpan ? (getAttr(providerSpan, 'llm.response.model') || getAttr(providerSpan, 'llm.request.model') || '') : ''

    return (
        <div className="space-y-4">
            {/* Always show input/output distribution */}
            {totalTokens > 0 && (
                <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
                    <div className="flex items-center gap-2 mb-3">
                        <Zap className="h-4 w-4 text-brand-main-400" />
                        <span className="font-medium text-sm text-zinc-200">Token Distribution</span>
                    </div>

                    {/* Visual bar breakdown */}
                    <div className="h-8 rounded-full overflow-hidden flex bg-brand-main-700 mb-3">
                        <div
                            className="bg-sky-500/80 flex items-center justify-center text-xs text-white font-medium"
                            style={{ width: `${(totalInput / totalTokens) * 100}%` }}
                            title={`Input: ${totalInput} tokens`}
                        >
                            Input ({formatTokens(totalInput)})
                        </div>
                        <div
                            className="bg-emerald-500/80 flex items-center justify-center text-xs text-white font-medium"
                            style={{ width: `${(totalOutput / totalTokens) * 100}%` }}
                            title={`Output: ${totalOutput} tokens`}
                        >
                            Output ({formatTokens(totalOutput)})
                        </div>
                    </div>

                    <div className="grid grid-cols-3 gap-3 text-xs">
                        <div className="flex items-center gap-2">
                            <div className="w-3 h-3 rounded bg-sky-500/80" />
                            <span className="text-zinc-400">Input:</span>
                            <span className="font-mono text-sky-400">{formatTokens(totalInput)}</span>
                            <span className="text-zinc-500">({calculatePercentage(totalInput, totalTokens, 0)})</span>
                        </div>
                        <div className="flex items-center gap-2">
                            <div className="w-3 h-3 rounded bg-emerald-500/80" />
                            <span className="text-zinc-400">Output:</span>
                            <span className="font-mono text-emerald-400">{formatTokens(totalOutput)}</span>
                            <span className="text-zinc-500">({calculatePercentage(totalOutput, totalTokens, 0)})</span>
                        </div>
                        <div className="flex items-center gap-2">
                            <span className="text-zinc-400">Ratio:</span>
                            <span className="font-mono text-zinc-200">1:{(totalOutput / Math.max(totalInput, 1)).toFixed(2)}</span>
                        </div>
                    </div>
                </div>
            )}

            {/* Detailed breakdown section */}
            {hasDetailedBreakdown ? (
                <>
                    {/* Prompt Token Breakdown */}
                    {(cachedTokens > 0 || promptDetails) && (
                        <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
                            <div className="flex items-center gap-2 mb-3">
                                <Target className="h-4 w-4 text-sky-400" />
                                <span className="font-medium text-sm text-zinc-200">Input Token Breakdown</span>
                            </div>

                            {/* Visual bar breakdown */}
                            <div className="h-6 rounded-full overflow-hidden flex bg-brand-main-700 mb-3">
                                {cachedTokens > 0 && totalInput > 0 && (
                                    <div
                                        className="bg-emerald-500/80 flex items-center justify-center text-[10px] text-white font-medium"
                                        style={{ width: `${(cachedTokens / totalInput) * 100}%` }}
                                        title={`Cached: ${cachedTokens} tokens`}
                                    >
                                        {cachedTokens > 50 && 'Cached'}
                                    </div>
                                )}
                                <div
                                    className="bg-sky-500/80 flex items-center justify-center text-[10px] text-white font-medium flex-1"
                                    title={`Computed: ${totalInput - cachedTokens} tokens`}
                                >
                                    {totalInput - cachedTokens > 50 && 'Computed'}
                                </div>
                            </div>

                            <div className="grid grid-cols-2 gap-3 text-xs">
                                {cachedTokens > 0 && (
                                    <div className="flex items-center gap-2">
                                        <div className="w-3 h-3 rounded bg-emerald-500/80" />
                                        <span className="text-zinc-400">Cached:</span>
                                        <span className="font-mono text-emerald-400">{formatTokens(cachedTokens)}</span>
                                        <span className="text-zinc-500">({calculatePercentage(cachedTokens, totalInput)})</span>
                                    </div>
                                )}
                                <div className="flex items-center gap-2">
                                    <div className="w-3 h-3 rounded bg-sky-500/80" />
                                    <span className="text-zinc-400">Computed:</span>
                                    <span className="font-mono text-sky-400">{formatTokens(totalInput - cachedTokens)}</span>
                                </div>
                            </div>
                        </div>
                    )}

                    {/* Completion Token Breakdown */}
                    {(reasoningTokens > 0 || completionDetails) && (
                        <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
                            <div className="flex items-center gap-2 mb-3">
                                <Sparkles className="h-4 w-4 text-violet-400" />
                                <span className="font-medium text-sm text-zinc-200">Output Token Breakdown</span>
                            </div>

                            {/* Visual bar breakdown */}
                            <div className="h-6 rounded-full overflow-hidden flex bg-brand-main-700 mb-3">
                                {reasoningTokens > 0 && totalOutput > 0 && (
                                    <div
                                        className="bg-violet-500/80 flex items-center justify-center text-[10px] text-white font-medium"
                                        style={{ width: `${(reasoningTokens / totalOutput) * 100}%` }}
                                        title={`Reasoning: ${reasoningTokens} tokens`}
                                    >
                                        {reasoningTokens > 50 && 'Reasoning'}
                                    </div>
                                )}
                                {audioTokens > 0 && totalOutput > 0 && (
                                    <div
                                        className="bg-amber-500/80 flex items-center justify-center text-[10px] text-white font-medium"
                                        style={{ width: `${(audioTokens / totalOutput) * 100}%` }}
                                        title={`Audio: ${audioTokens} tokens`}
                                    >
                                        {audioTokens > 50 && 'Audio'}
                                    </div>
                                )}
                                <div
                                    className="bg-emerald-500/80 flex items-center justify-center text-[10px] text-white font-medium flex-1"
                                    title={`Text: ${totalOutput - reasoningTokens - audioTokens} tokens`}
                                >
                                    {totalOutput - reasoningTokens - audioTokens > 50 && 'Text'}
                                </div>
                            </div>

                            <div className="grid grid-cols-3 gap-3 text-xs">
                                {reasoningTokens > 0 && (
                                    <div className="flex items-center gap-2">
                                        <div className="w-3 h-3 rounded bg-violet-500/80" />
                                        <span className="text-zinc-400">Reasoning:</span>
                                        <span className="font-mono text-violet-400">{formatTokens(reasoningTokens)}</span>
                                    </div>
                                )}
                                {audioTokens > 0 && (
                                    <div className="flex items-center gap-2">
                                        <div className="w-3 h-3 rounded bg-amber-500/80" />
                                        <span className="text-zinc-400">Audio:</span>
                                        <span className="font-mono text-amber-400">{formatTokens(audioTokens)}</span>
                                    </div>
                                )}
                                <div className="flex items-center gap-2">
                                    <div className="w-3 h-3 rounded bg-emerald-500/80" />
                                    <span className="text-zinc-400">Text:</span>
                                    <span className="font-mono text-emerald-400">{formatTokens(totalOutput - reasoningTokens - audioTokens)}</span>
                                </div>
                            </div>
                        </div>
                    )}

                    {/* Per-Message Token Breakdown */}
                    {perMessageTokens.length > 0 && (
                        <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
                            <div className="flex items-center gap-2 mb-3">
                                <MessageSquare className="h-4 w-4 text-sky-400" />
                                <span className="font-medium text-sm text-zinc-200">Per-Message Token Estimates</span>
                                <Badge variant="outline" className="text-[10px] text-zinc-400 border-brand-main-500">
                                    Estimated
                                </Badge>
                            </div>

                            <div className="space-y-2">
                                {perMessageTokens.map((tokens, idx) => (
                                    <div key={idx} className="flex items-center gap-3">
                                        <span className="text-xs text-zinc-400 w-20">Message {idx + 1}</span>
                                        <div className="flex-1 h-4 bg-brand-main-700 rounded-full overflow-hidden">
                                            <div
                                                className="h-full bg-sky-500/60 rounded-full"
                                                style={{
                                                    width: `${Math.min((tokens / Math.max(...perMessageTokens)) * 100, 100)}%`
                                                }}
                                            />
                                        </div>
                                        <span className="font-mono text-xs text-zinc-200 w-16 text-right">
                                            {formatTokens(tokens)}
                                        </span>
                                    </div>
                                ))}
                            </div>
                        </div>
                    )}
                </>
            ) : (
                <div className="bg-brand-main-600/10 rounded-md p-4 border border-brand-main-500">
                    <div className="flex items-center gap-2 text-zinc-400">
                        <Info className="h-4 w-4" />
                        <span className="text-sm">No detailed token breakdown available for this model.</span>
                    </div>
                    <p className="text-xs text-zinc-500 mt-2">
                        {model && model.includes('gpt-4-0613') ? (
                            <>The <code className="text-zinc-400">gpt-4-0613</code> model does not return detailed token breakdown. Try using newer models like <code className="text-zinc-400">gpt-4-turbo</code>, <code className="text-zinc-400">gpt-4o</code>, or <code className="text-zinc-400">o1</code> for cached/reasoning token details.</>
                        ) : model && (model.includes('gpt-3.5') || model.includes('gpt-4-0314')) ? (
                            <>Older OpenAI models do not return detailed token breakdown. Use <code className="text-zinc-400">gpt-4-turbo</code>, <code className="text-zinc-400">gpt-4o</code>, or newer for detailed breakdowns.</>
                        ) : (
                            <>Detailed breakdown (cached tokens, reasoning tokens, etc.) is available for newer models with prompt caching or reasoning capabilities.</>
                        )}
                    </p>
                </div>
            )}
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
        const parsedData = safeJsonParse<any>(data, null)
        if (parsedData === null) {
            // Plain text, return as-is
            return [{ text: data }]
        }
        parsed = parsedData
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

function IOViewer({ title, icon: Icon, rawData, formattedText, viewMode, isEmbedding = false }: {
    title: string
    icon: any
    rawData: any
    formattedText?: string
    viewMode: 'formatted' | 'json'
    isEmbedding?: boolean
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
        const parsed = safeJsonParse<any>(rawData, rawData)
        parsedJson = parsed
    }

    // Helper to extract embedding summary from data
    const extractEmbeddingSummary = (data: any) => {
        if (!data) return null

        let parsed = data
        if (typeof data === 'string') {
            const parsedData = safeJsonParse<any>(data, null)
            if (parsedData === null) {
                // If it's already a formatted embedding summary string, just display it
                if (data.includes('dim') || data.includes('Embedding')) {
                    return { formatted: data }
                }
                return null
            }
            parsed = parsedData
        }

        // Check if this is a formatted embedding summary string
        if (typeof parsed === 'string' && (parsed.includes('dim') || parsed.includes('Embedding'))) {
            return { formatted: parsed }
        }

        // Extract embedding metadata from response structure
        if (parsed.dimension || parsed.magnitude || parsed.hash) {
            return {
                dimension: parsed.dimension,
                magnitude: parsed.magnitude,
                isNormalized: parsed.is_normalized || parsed.isNormalized,
                hash: parsed.hash,
                minValue: parsed.min_value || parsed.minValue,
                maxValue: parsed.max_value || parsed.maxValue,
                meanValue: parsed.mean_value || parsed.meanValue,
            }
        }

        return null
    }

    const renderEmbeddingFormatted = () => {
        const summary = extractEmbeddingSummary(rawData)

        if (summary?.formatted) {
            return (
                <div className="text-sm text-zinc-200 font-mono bg-zinc-800/50 p-3 rounded">
                    {summary.formatted}
                </div>
            )
        }

        if (summary) {
            return (
                <div className="space-y-2">
                    <div className="grid grid-cols-2 gap-2 text-xs">
                        <div className="bg-zinc-800/50 p-2 rounded">
                            <span className="text-zinc-400">Dimension:</span>
                            <span className="ml-2 text-zinc-200 font-mono">{summary.dimension || 'N/A'}</span>
                        </div>
                        <div className="bg-zinc-800/50 p-2 rounded">
                            <span className="text-zinc-400">Magnitude:</span>
                            <span className="ml-2 text-zinc-200 font-mono">{summary.magnitude || 'N/A'}</span>
                        </div>
                        {summary.isNormalized !== undefined && (
                            <div className="bg-zinc-800/50 p-2 rounded">
                                <span className="text-zinc-400">Normalized:</span>
                                <span className={cn(
                                    "ml-2 font-mono",
                                    summary.isNormalized ? "text-green-400" : "text-yellow-400"
                                )}>
                                    {summary.isNormalized ? 'Yes' : 'No'}
                                </span>
                            </div>
                        )}
                        {summary.hash && (
                            <div className="bg-zinc-800/50 p-2 rounded">
                                <span className="text-zinc-400">Hash:</span>
                                <span className="ml-2 text-zinc-200 font-mono text-[10px]">{summary.hash}</span>
                            </div>
                        )}
                    </div>
                    {(summary.minValue !== undefined || summary.maxValue !== undefined) && (
                        <div className="bg-zinc-800/30 p-2 rounded text-xs">
                            <span className="text-zinc-400">Range:</span>
                            <span className="ml-2 text-zinc-200 font-mono">
                                [{summary.minValue?.toFixed(4) ?? 'N/A'}, {summary.maxValue?.toFixed(4) ?? 'N/A'}]
                            </span>
                            {summary.meanValue !== undefined && (
                                <>
                                    <span className="ml-4 text-zinc-400">Mean:</span>
                                    <span className="ml-2 text-zinc-200 font-mono">{summary.meanValue?.toFixed(4)}</span>
                                </>
                            )}
                        </div>
                    )}
                </div>
            )
        }

        // Fallback to displaying the raw content as text
        if (typeof rawData === 'string') {
            return (
                <div className="text-sm text-zinc-200 font-mono bg-zinc-800/50 p-3 rounded whitespace-pre-wrap">
                    {rawData}
                </div>
            )
        }

        return <span className="text-xs text-zinc-500">No embedding data captured</span>
    }

    const renderFormatted = () => {
        // For embedding outputs, use special formatting
        if (isEmbedding && title.includes('Output')) {
            return renderEmbeddingFormatted()
        }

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
                {isEmbedding && title.includes('Output') && (
                    <Badge variant="outline" className="text-[10px] uppercase tracking-wider px-1.5 py-0 text-violet-400 border-violet-500/20 bg-violet-500/5">
                        vector
                    </Badge>
                )}
                {role && !isEmbedding && (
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

    const isError = summary.status?.toUpperCase() === 'ERROR'

    // Detect if this is an embedding trace (the main request, not internal cache operations)
    // Only check the root span (gateway.embeddings) to distinguish from chat completions that use semantic cache
    const rootSpan = spans.find(s => !s.parentSpanId || !spans.find(p => p.spanId === s.parentSpanId))
    const isEmbedding = rootSpan?.spanName === 'gateway.embeddings' ||
        (rootSpan && getAttr(rootSpan, 'gateway.command.type') === 'Embeddings')

    // Find primary span for output extraction
    const primarySpan = spans.find(span =>
        span.spanName.startsWith('provider.') ||
        getAttr(span, 'observation.type') === 'GENERATION'
    ) || spans[0]

    // Get raw data for JSON view
    const inputRaw = getAttr(spans[0], 'trace.input') || getAttr(spans[0], 'input')

    // For embeddings, try to get the embedding output format first
    const embeddingOutput = isEmbedding ? (
        getAttr(primarySpan, 'embedding.output') ||
        getAttr(primarySpan, 'trace.output') ||
        getAttr(primarySpan, 'output')
    ) : null

    const outputRawJson = embeddingOutput ||
        getAttr(primarySpan, 'llm.response.choices') ||
        getAttr(primarySpan, 'trace.output') ||
        getAttr(primarySpan, 'output')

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
                            {isEmbedding && (
                                <Badge variant="outline" className="gap-1 text-violet-400 border-violet-500/30 bg-violet-500/10">
                                    <Database className="h-3 w-3" />
                                    Embedding
                                </Badge>
                            )}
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
                                    title={isEmbedding ? "Input Text" : "Input"}
                                    icon={MessageSquare}
                                    rawData={inputRaw}
                                    viewMode={ioViewMode}
                                />
                                <IOViewer
                                    title={isEmbedding ? "Embedding Output" : "Output"}
                                    icon={isEmbedding ? Database : Sparkles}
                                    rawData={outputRawJson}
                                    viewMode={ioViewMode}
                                    isEmbedding={isEmbedding}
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
                                        <AttributeRow label="Start Time" value={dayjs(spans[0]?.timestamp ? new Date((typeof spans[0].timestamp.seconds === 'bigint' ? safeBigIntToNumber(spans[0].timestamp.seconds) : Number(spans[0].timestamp.seconds)) * 1000) : new Date()).format('MMM D, YYYY HH:mm:ss.SSS')} />
                                    </div>
                                </div>
                            </div>
                        </TabsContent>

                        <TabsContent value="tokens" className="m-0 h-full overflow-auto">
                            <div className="px-3 space-y-4">
                                {/* Token Summary */}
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

                                {/* Token Breakdown Visualization */}
                                <TokenBreakdownSection
                                    spans={spans}
                                    inputTokens={summary.tokens.inputTokens}
                                    outputTokens={summary.tokens.outputTokens}
                                />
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
    const parsedValue = isJson ? safeJsonParse<any>(value, value) : value

    return (
        <div className="flex items-center justify-between gap-2 py-2 border-b border-brand-main-500 last:border-0" onClick={onClick}>
            <span className="text-xs font-medium text-zinc-400 shrink-0">{label}</span>
            {isJson ? (
                <pre className="text-xs font-mono text-zinc-200 bg-brand-main-600/20 p-2 rounded overflow-x-auto whitespace-pre-wrap break-all text-right flex-1 min-w-0">
                    {JSON.stringify(parsedValue, null, 2)}
                </pre>
            ) : (
                <span className="text-xs font-mono whitespace-pre-wrap text-zinc-200 break-all text-right flex-1 min-w-0">{value}</span>
            )}
            {children}
        </div>
    )
}

// Event card component with expand/collapse
function EventCard({
    event,
    index,
    previousEvent,
    traceStartTime
}: {
    event: { name: string; timestamp: any; attributes?: Record<string, any> }
    index: number
    previousEvent?: { name: string; timestamp: any; attributes?: Record<string, any> }
    traceStartTime: any
}) {
    const [isExpanded, setIsExpanded] = useState(false)

    // Get event icon and color based on name
    const getEventIcon = (name: string) => {
        if (name.includes('error') || name.includes('exception')) {
            return { Icon: AlertCircle, color: 'text-rose-400', bg: 'bg-rose-500/20', border: 'border-rose-500' }
        }
        if (name.includes('warning') || name.includes('warn')) {
            return { Icon: AlertTriangle, color: 'text-amber-400', bg: 'bg-amber-500/20', border: 'border-amber-500' }
        }
        if (name.includes('start') || name.includes('begin')) {
            return { Icon: Play, color: 'text-sky-400', bg: 'bg-sky-500/20', border: 'border-sky-500' }
        }
        if (name.includes('end') || name.includes('complete')) {
            return { Icon: Square, color: 'text-emerald-400', bg: 'bg-emerald-500/20', border: 'border-emerald-500' }
        }
        return { Icon: Activity, color: 'text-violet-400', bg: 'bg-violet-500/20', border: 'border-violet-500' }
    }

    const { Icon, color, bg, border } = getEventIcon(event.name)

    // Calculate relative time from trace start
    let relativeTime = ''
    if (event.timestamp && traceStartTime) {
        try {
            const eventTime = timestampToMs(event.timestamp)
            const startTime = timestampToMs(traceStartTime)
            const timeDiff = eventTime - startTime

            if (timeDiff < 1000) {
                relativeTime = `+${timeDiff.toFixed(0)}ms`
            } else {
                relativeTime = `+${(timeDiff / 1000).toFixed(2)}s`
            }
        } catch (e) {
            relativeTime = 'N/A'
        }
    }

    // Calculate duration from previous event
    let durationFromPrev = ''
    if (previousEvent && previousEvent.timestamp && event.timestamp) {
        try {
            const prevEventTime = timestampToMs(previousEvent.timestamp)
            const currEventTime = timestampToMs(event.timestamp)
            const diff = currEventTime - prevEventTime

            if (diff < 1000) {
                durationFromPrev = `${diff.toFixed(0)}ms`
            } else {
                durationFromPrev = `${(diff / 1000).toFixed(2)}s`
            }
        } catch (e) {
            durationFromPrev = ''
        }
    }

    return (
        <div className="relative pl-6 pb-4 border-l-2 border-brand-main-500 last:border-0">
            <div className={cn("absolute left-[-5px] top-0 w-2.5 h-2.5 rounded-full", border, bg)} />

            {/* Duration indicator between events */}
            {durationFromPrev && (
                <div className="absolute left-[-2px] top-6 text-[10px] text-white/30 font-mono">
                    ↓ {durationFromPrev}
                </div>
            )}

            <div className={cn("rounded-lg p-4 border cursor-pointer transition-colors", bg, border, "hover:bg-opacity-30")}>
                <div className="flex items-center justify-between mb-2">
                    <div className="flex items-center gap-2">
                        <Icon className={cn("w-4 h-4", color)} />
                        <span className={cn("font-medium text-sm", color)}>{event.name}</span>
                    </div>
                    <div className="flex items-center gap-3">
                        <span className="text-xs font-mono text-white/50">{relativeTime}</span>
                        <span className="text-[10px] font-mono text-white/30">
                            {formatTimestamp(event.timestamp).split(" ")[1]}
                        </span>
                        {event.attributes && Object.keys(event.attributes).length > 0 && (
                            <button
                                onClick={() => setIsExpanded(!isExpanded)}
                                className="text-white/40 hover:text-white/70"
                            >
                                {isExpanded ? <ChevronDown className="w-4 h-4" /> : <ChevronRight className="w-4 h-4" />}
                            </button>
                        )}
                    </div>
                </div>

                {isExpanded && event.attributes && Object.keys(event.attributes).length > 0 && (
                    <div className="mt-3 pt-3 border-t border-white/10">
                        <div className="text-xs text-white/50 mb-2">Event Attributes:</div>
                        <div className="bg-brand-main-700/30 rounded p-2">
                            <JsonViewer data={event.attributes} />
                        </div>
                    </div>
                )}
            </div>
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
                            <Accordion type="multiple" defaultValue={["LLM", "Gen AI", "HTTP", "General"]} className="space-y-3">
                                {(() => {
                                    // Use the improved grouping from attribute-formatter
                                    const improvedGroups = groupAttributesByPrefix(span.spanAttributes)

                                    return Array.from(improvedGroups.entries()).map(([groupName, attrs]) => {
                                        if (Object.keys(attrs).length === 0) return null

                                        const description = getGroupDescription(groupName)
                                        const sortedKeys = sortAttributeKeys(Object.keys(attrs))
                                        const sortedAttrs = Object.fromEntries(
                                            sortedKeys.map(key => [key, attrs[key]])
                                        )

                                        return (
                                            <AccordionItem key={groupName} value={groupName} className="border border-brand-main-500 rounded-lg px-4 bg-brand-main-600/10">
                                                <AccordionTrigger className="hover:no-underline py-3">
                                                    <div className="flex flex-col items-start gap-1 w-full">
                                                        <div className="flex items-center gap-2">
                                                            <span className="font-medium text-sm text-zinc-200">{groupName}</span>
                                                            <Badge variant="outline" className="text-[10px] py-0 px-1.5 bg-brand-main-600/20 text-white/50 border-brand-main-500">
                                                                {Object.keys(attrs).length}
                                                            </Badge>
                                                        </div>
                                                        {description && (
                                                            <span className="text-xs text-white/40">{description}</span>
                                                        )}
                                                    </div>
                                                </AccordionTrigger>
                                                <AccordionContent>
                                                    <div className="space-y-0">
                                                        {Object.entries(sortedAttrs).map(([key, value]) => (
                                                            <AttributeDisplay key={key} attrKey={key} value={value} />
                                                        ))}
                                                    </div>
                                                </AccordionContent>
                                            </AccordionItem>
                                        )
                                    })
                                })()}
                            </Accordion>
                        </div>
                    </TabsContent>

                    <TabsContent value="events" className="m-0 pb-6 h-full overflow-auto">
                        <div className="px-6">
                            {events.length > 0 ? (
                                <div className="space-y-3">
                                    {events.map((event: { name: string; timestamp: any; attributes?: Record<string, any> }, index: number) => {
                                        // Get event icon and color based on name
                                        const getEventIcon = (name: string) => {
                                            if (name.includes('error') || name.includes('exception')) {
                                                return { Icon: AlertCircle, color: 'text-rose-400', bg: 'bg-rose-500/20', border: 'border-rose-500' }
                                            }
                                            if (name.includes('warning') || name.includes('warn')) {
                                                return { Icon: AlertTriangle, color: 'text-amber-400', bg: 'bg-amber-500/20', border: 'border-amber-500' }
                                            }
                                            if (name.includes('start') || name.includes('begin')) {
                                                return { Icon: Play, color: 'text-sky-400', bg: 'bg-sky-500/20', border: 'border-sky-500' }
                                            }
                                            if (name.includes('end') || name.includes('complete')) {
                                                return { Icon: Square, color: 'text-emerald-400', bg: 'bg-emerald-500/20', border: 'border-emerald-500' }
                                            }
                                            return { Icon: Activity, color: 'text-violet-400', bg: 'bg-violet-500/20', border: 'border-violet-500' }
                                        }

                                        const { Icon, color, bg, border } = getEventIcon(event.name)

                                        // Calculate relative time from trace start
                                        const traceStartTime: any = span.timestamp
                                        let relativeTime = ''
                                        let timeDiff = 0

                                        if (event.timestamp && traceStartTime) {
                                            try {
                                                const eventTime = timestampToMs(event.timestamp as any)
                                                const startTime = timestampToMs(traceStartTime)
                                                timeDiff = eventTime - startTime

                                                if (timeDiff < 1000) {
                                                    relativeTime = `+${timeDiff.toFixed(0)}ms`
                                                } else {
                                                    relativeTime = `+${(timeDiff / 1000).toFixed(2)}s`
                                                }
                                            } catch (e) {
                                                relativeTime = 'N/A'
                                            }
                                        }

                                        // Calculate duration from previous event
                                        let durationFromPrev = ''
                                        if (index > 0 && events[index - 1].timestamp && event.timestamp) {
                                            try {
                                                const prevEventTime = timestampToMs(events[index - 1].timestamp)
                                                const currEventTime = timestampToMs(event.timestamp)
                                                const diff = currEventTime - prevEventTime

                                                if (diff < 1000) {
                                                    durationFromPrev = `${diff.toFixed(0)}ms`
                                                } else {
                                                    durationFromPrev = `${(diff / 1000).toFixed(2)}s`
                                                }
                                            } catch (e) {
                                                durationFromPrev = ''
                                            }
                                        }

                                        const [isExpanded, setIsExpanded] = useState(false)

                                        return (
                                            <div
                                                key={index}
                                                className="relative pl-6 pb-4 border-l-2 border-brand-main-500 last:border-0"
                                            >
                                                <div className={cn("absolute left-[-5px] top-0 w-2.5 h-2.5 rounded-full", border, bg)} />

                                                {/* Duration indicator between events */}
                                                {durationFromPrev && (
                                                    <div className="absolute left-[-2px] top-6 text-[10px] text-white/30 font-mono">
                                                        ↓ {durationFromPrev}
                                                    </div>
                                                )}

                                                <div className={cn("rounded-lg p-4 border cursor-pointer transition-colors", bg, border, "hover:bg-opacity-30")}>
                                                    <div className="flex items-center justify-between mb-2">
                                                        <div className="flex items-center gap-2">
                                                            <Icon className={cn("w-4 h-4", color)} />
                                                            <span className={cn("font-medium text-sm", color)}>{event.name}</span>
                                                        </div>
                                                        <div className="flex items-center gap-3">
                                                            <span className="text-xs font-mono text-white/50">{relativeTime}</span>
                                                            <span className="text-[10px] font-mono text-white/30">
                                                                {formatTimestamp(event.timestamp).split(" ")[1]}
                                                            </span>
                                                            {event.attributes && Object.keys(event.attributes).length > 0 && (
                                                                <button
                                                                    onClick={() => setIsExpanded(!isExpanded)}
                                                                    className="text-white/40 hover:text-white/70"
                                                                >
                                                                    {isExpanded ? <ChevronDown className="w-4 h-4" /> : <ChevronRight className="w-4 h-4" />}
                                                                </button>
                                                            )}
                                                        </div>
                                                    </div>

                                                    {isExpanded && event.attributes && Object.keys(event.attributes).length > 0 && (
                                                        <div className="mt-3 pt-3 border-t border-white/10">
                                                            <div className="text-xs text-white/50 mb-2">Event Attributes:</div>
                                                            <div className="bg-brand-main-700/30 rounded p-2">
                                                                <JsonViewer data={event.attributes} />
                                                            </div>
                                                        </div>
                                                    )}
                                                </div>
                                            </div>
                                        )
                                    })}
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
