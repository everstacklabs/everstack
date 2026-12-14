import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { getSpanTokens } from './span-metrics'
import { traceTokenSpans } from './trace-cost'
import { getAttr } from './traces-common'

function detail(span: Span | undefined, key: string): unknown {
  const value = span && getAttr(span, key)
  if (value == null || value === '') return null
  if (typeof value !== 'string') return value
  try {
    return JSON.parse(value)
  } catch {
    return value
  }
}

// A provider's per-message ordering and raw details describe one call.
// Only the additive counts can be combined across retries and providers.
export function traceTokenBreakdown(spans: Span[]) {
  const selected = traceTokenSpans(spans)
  const counts = {
    inputTokens: 0, outputTokens: 0, totalTokens: 0, unsplitTokens: 0,
    freshInputTokens: 0, cacheReadTokens: 0, cacheWriteTokens: 0, cacheWrite1hTokens: 0,
    reasoningTokens: 0, audioTokens: 0, textTokens: 0, otherOutputTokens: 0,
    invalidSpans: 0, inconsistentTotals: 0,
  }
  for (const span of selected) {
    const t = getSpanTokens(span)
    if (t.invalid) {
      counts.invalidSpans++
      continue
    }
    counts.inputTokens += t.input
    counts.outputTokens += t.output
    counts.totalTokens += t.total
    const remaining = t.total - t.input - t.output
    if (remaining < 0 || t.invalidTotal) counts.inconsistentTotals++
    if (remaining > 0) counts.unsplitTokens += remaining
    counts.freshInputTokens += t.input - t.cacheRead - t.cacheWrite
    counts.cacheReadTokens += t.cacheRead
    counts.cacheWriteTokens += t.cacheWrite
    counts.cacheWrite1hTokens += t.cacheWrite1h
    counts.reasoningTokens += t.reasoning
    counts.audioTokens += t.audio
    counts.textTokens += t.text
    counts.otherOutputTokens += t.output - t.reasoning - t.audio - t.text
  }

  const singleSpan = selected.length === 1 && !counts.invalidSpans ? selected[0] : undefined
  const perMessage = detail(singleSpan, 'llm.tokens.per_message')
  const perMessageTokens: number[] =
    Array.isArray(perMessage) && perMessage.every((n) => Number.isSafeInteger(n) && n >= 0) ? perMessage : []

  return {
    singleSpan,
    spanIds: selected.map((s) => s.spanId),
    breakdown: {
      ...counts,
      cachedTokens: counts.cacheReadTokens,
      promptDetails: detail(singleSpan, 'llm.tokens.prompt_details'),
      completionDetails: detail(singleSpan, 'llm.tokens.completion_details'),
      perMessageTokens,
    },
  }
}
