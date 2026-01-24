import type { Span } from "@everstack/proto/everstack/traces/v1/traces_pb"
import { getAttr, getMetric } from "./traces-common"
import { getProviderName } from "./extract-provider-name"

export interface TraceSummaryMetrics {
    inputTokens: number
    outputTokens: number
    totalTokens: number
    totalCost: number
    latency: number
}

export interface TraceSummary {
    provider: string
    model: string
    status: string
    latency: number
    cost: number
    tokens: TraceSummaryMetrics
    output?: string
    correlationId?: string
}

/**
 * Find the primary provider span (deepest provider.* span) for user-facing display
 * This is typically the actual LLM API call (e.g., provider.openai.chat)
 */
export function findPrimaryProviderSpan(spans: Span[]): Span | undefined {
    // Filter to provider spans only
    const providerSpans = spans.filter(span =>
        span.spanName.startsWith('provider.') ||
        getAttr(span, 'observation.type') === 'GENERATION'
    )

    if (providerSpans.length === 0) {
        // Fallback to root span if no provider spans found
        return spans.find(s => !s.parentSpanId || !spans.find(p => p.spanId === s.parentSpanId))
    }

    // Find the deepest provider span (one with no provider children)
    const deepestProviderSpan = providerSpans.find(span => {
        const children = spans.filter(s => s.parentSpanId === span.spanId)
        const hasProviderChildren = children.some(child =>
            child.spanName.startsWith('provider.') ||
            getAttr(child, 'observation.type') === 'GENERATION'
        )
        return !hasProviderChildren
    })

    return deepestProviderSpan || providerSpans[0]
}

/**
 * Aggregate metrics from all spans in a trace
 */
export function aggregateTraceMetrics(spans: Span[]): TraceSummaryMetrics {
    let inputTokens = 0
    let outputTokens = 0
    let totalTokens = 0
    let totalCost = 0
    let maxEndTime = BigInt(0)
    let minStartTime = BigInt(Number.MAX_SAFE_INTEGER)

    for (const span of spans) {
        // Aggregate tokens
        const spanInputTokens = getMetric(span, 'llm.tokens.input')
        const spanOutputTokens = getMetric(span, 'llm.tokens.output')
        const spanTotalTokens = getMetric(span, 'llm.tokens.total')

        inputTokens += spanInputTokens
        outputTokens += spanOutputTokens
        totalTokens += spanTotalTokens > 0 ? spanTotalTokens : (spanInputTokens + spanOutputTokens)

        // Aggregate cost
        totalCost += getMetric(span, 'llm.cost.total')

        // Calculate time bounds for latency
        if (span.timestamp) {
            const startTime = (
                (typeof span.timestamp.seconds === 'bigint' ? span.timestamp.seconds : BigInt(span.timestamp.seconds || 0)) * BigInt(1_000_000_000) +
                (typeof span.timestamp.nanos === 'bigint' ? span.timestamp.nanos : BigInt(span.timestamp.nanos || 0))
            )
            const endTime = startTime + (typeof span.duration === 'bigint' ? span.duration : BigInt(span.duration || 0))

            if (startTime < minStartTime) minStartTime = startTime
            if (endTime > maxEndTime) maxEndTime = endTime
        }
    }

    // Calculate total latency in nanoseconds
    const latency = minStartTime !== BigInt(Number.MAX_SAFE_INTEGER)
        ? Number(maxEndTime - minStartTime)
        : 0

    return {
        inputTokens,
        outputTokens,
        totalTokens: totalTokens > 0 ? totalTokens : (inputTokens + outputTokens),
        totalCost,
        latency
    }
}

/**
 * Extract a flattened trace summary from spans for user-facing display
 */
export function extractTraceSummary(spans: Span[]): TraceSummary | null {
    if (!spans || spans.length === 0) return null

    const primarySpan = findPrimaryProviderSpan(spans)
    if (!primarySpan) return null

    const metrics = aggregateTraceMetrics(spans)

    // Extract provider and model info from primary span
    const provider = getProviderName(primarySpan) || 'unknown'
    const model = getAttr(primarySpan, 'llm.response.model') ||
        getAttr(primarySpan, 'llm.request.model') ||
        getAttr(primarySpan, 'model.resolved') ||
        'unknown'

    // Extract status
    const status = (primarySpan.statusCode || 'UNSET').toUpperCase()

    // Extract full output (no truncation)
    let output: string | undefined
    const responseChoices = getAttr(primarySpan, 'llm.response.choices')
    if (responseChoices) {
        try {
            const choices = typeof responseChoices === 'string'
                ? JSON.parse(responseChoices)
                : responseChoices

            if (Array.isArray(choices) && choices.length > 0) {
                const firstChoice = choices[0]

                // Handle different message content formats
                let messageContent = firstChoice.message?.content || firstChoice.text || ''

                // If content is an array of parts (e.g., [{type: "text", text: "..."}]), extract text
                if (Array.isArray(messageContent)) {
                    messageContent = messageContent
                        .map((part: any) => {
                            if (typeof part === 'string') return part
                            if (part.text) return part.text
                            if (part.value) return part.value
                            return ''
                        })
                        .filter(Boolean)
                        .join('\n')
                }
                // If content is an object (e.g., {type: "text", text: "..."}), extract the text
                else if (typeof messageContent === 'object' && messageContent !== null) {
                    messageContent = messageContent.text || messageContent.value || JSON.stringify(messageContent)
                }

                // Store full output without truncation
                output = String(messageContent)
            }
        } catch (e) {
            // Ignore parse errors
        }
    }

    // Extract correlation ID
    const correlationId = getAttr(primarySpan, 'correlation.id') ||
        getAttr(primarySpan, 'correlation_id')

    return {
        provider,
        model,
        status,
        latency: metrics.latency,
        cost: metrics.totalCost,
        tokens: {
            inputTokens: metrics.inputTokens,
            outputTokens: metrics.outputTokens,
            totalTokens: metrics.totalTokens,
            totalCost: metrics.totalCost,
            latency: metrics.latency
        },
        output,
        correlationId
    }
}
