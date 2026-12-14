import { canonicalSpanStatus, isSpanError } from '@/utils/span-status'
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { getAttr } from './traces-common'
import { getProviderName, getSpanModelName, PROVIDER_ATTR_KEYS } from './extract-provider-name'
import { traceCostJson, traceTokenSpans } from './trace-cost'
import { getSpanTokens, isGenerationSpan } from './span-metrics'

// A trace's token/cost-bearing spans are its LLM generations, whatever SDK
// produced them (gateway provider.* spans, OTel GenAI, or coding agents like
// Claude Code whose model calls are `claude_code.llm_request`).
function isProviderSpan(span: Span): boolean {
  return isGenerationSpan(span)
}

function isAgentTurnSpan(span: Span): boolean {
  return span.spanName.startsWith('agent.turn.')
}

export interface TraceSummaryMetrics {
  inputTokens: number
  outputTokens: number
  totalTokens: number
  totalCost: number
  pricedSpans: number
  unpricedSpans: number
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

// Match the trace query's (Timestamp, SpanId) ordering. Export batches and
// span trees can arrive out of order, including a failed attempt after success.
function latest(spans: Span[]) {
  return spans.reduce<Span | undefined>((best, span) => {
    if (!best) return span
    const seconds = span.timestamp?.seconds ?? 0n
    const prior = best.timestamp?.seconds ?? 0n
    if (seconds !== prior) return seconds > prior ? span : best
    const nanos = span.timestamp?.nanos ?? 0
    const before = best.timestamp?.nanos ?? 0
    if (nanos !== before) return nanos > before ? span : best
    return span.spanId > best.spanId ? span : best
  }, undefined)
}

export function findPrimaryProviderSpan(spans: Span[]): Span | undefined {
  const generations = spans.filter(isProviderSpan)
  const identified = generations.filter(
    (s) => getSpanModelName(s) || PROVIDER_ATTR_KEYS.some((k) => String(getAttr(s, k) ?? '').trim()),
  )
  const candidates = identified.length ? identified : generations
  return (
    latest(candidates.filter((s) => !isSpanError(s.statusCode))) ??
    latest(candidates) ??
    latest(spans.filter(isAgentTurnSpan)) ??
    spans.find((s) => !s.parentSpanId || !spans.some((p) => p.spanId === s.parentSpanId))
  )
}

/**
 * Aggregate metrics from all spans in a trace
 */
export function aggregateTraceMetrics(spans: Span[]): TraceSummaryMetrics {
  let inputTokens = 0
  let outputTokens = 0
  let totalTokens = 0
  const { totalCost, rows, unpricedSpanIds } = traceCostJson(spans)
  let maxEndTime = BigInt(0)
  let minStartTime = BigInt(Number.MAX_SAFE_INTEGER)
  const tokenSpans = traceTokenSpans(spans)

  for (const span of tokenSpans) {
    // Coalesce token/cost across vocabularies (gateway, OTel GenAI, coding
    // agents). getSpanTokens.total already folds in cache tokens and falls back
    // to input+output when no explicit total key exists.
    const t = getSpanTokens(span)
    inputTokens += t.input
    outputTokens += t.output
    totalTokens += t.total
  }

  for (const span of spans) {
    if (!span.timestamp) continue

    const startTime =
      (typeof span.timestamp.seconds === 'bigint'
        ? span.timestamp.seconds
        : BigInt(span.timestamp.seconds || 0)) *
        BigInt(1_000_000_000) +
      (typeof span.timestamp.nanos === 'bigint'
        ? span.timestamp.nanos
        : BigInt(span.timestamp.nanos || 0))
    const endTime =
      startTime +
      (typeof span.duration === 'bigint'
        ? span.duration
        : BigInt(span.duration || 0))

    if (startTime < minStartTime) minStartTime = startTime
    if (endTime > maxEndTime) maxEndTime = endTime
  }

  // Calculate total latency in nanoseconds
  const latency =
    minStartTime !== BigInt(Number.MAX_SAFE_INTEGER)
      ? Number(maxEndTime - minStartTime)
      : 0

  return {
    inputTokens,
    outputTokens,
    totalTokens: totalTokens > 0 ? totalTokens : inputTokens + outputTokens,
    totalCost,
    pricedSpans: rows.length,
    unpricedSpans: unpricedSpanIds.length,
    latency,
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
  const model = getSpanModelName(primarySpan) || 'unknown'

  // Extract status
  const status = canonicalSpanStatus(primarySpan.statusCode)

  // Extract full output (no truncation)
  let output: string | undefined
  const responseChoices = getAttr(primarySpan, 'llm.response.choices')
  if (responseChoices) {
    try {
      const choices =
        typeof responseChoices === 'string'
          ? JSON.parse(responseChoices)
          : responseChoices

      if (Array.isArray(choices) && choices.length > 0) {
        const firstChoice = choices[0]

        // Handle different message content formats
        let messageContent =
          firstChoice.message?.content || firstChoice.text || ''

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
        else if (
          typeof messageContent === 'object' &&
          messageContent !== null
        ) {
          messageContent =
            messageContent.text ||
            messageContent.value ||
            JSON.stringify(messageContent)
        }

        // Store full output without truncation
        output = String(messageContent)
      }
    } catch (e) {
      // Ignore parse errors
    }
  }

  // Extract correlation ID
  const correlationId =
    getAttr(primarySpan, 'correlation.id') ||
    getAttr(primarySpan, 'correlation_id')

  return {
    provider,
    model,
    status,
    latency: metrics.latency,
    cost: metrics.totalCost,
    tokens: metrics,
    output,
    correlationId,
  }
}
