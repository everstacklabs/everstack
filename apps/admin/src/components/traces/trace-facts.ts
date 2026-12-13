/**
 * One source for a trace's headline facts, shared by the detail header's meta
 * line and stat strip and by the trace summary pane, so they cannot disagree.
 *
 * Precedence: provider and model come from the spans first (the primary
 * provider span, via `extractTraceSummary`), then the trace row. Cost is derived from the same spans as the breakdown when available.
 * Duration and tokens use the row when available.
 */
import { useQuery } from '@tanstack/react-query'
import type { Span, Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { getTraceByID } from '@/server/traces'
import { extractTraceSummary } from '@/utils/trace-summary'
import { inferProviderFromModel } from '@/utils/infer-provider-from-model'
import { normalizeProviderId } from '@/utils/extract-provider-name'
import { isSpanError } from '@/utils/span-status'
import { getAttr } from '@/utils/traces-common'
import { safeBigIntToNumber } from '@/utils/trace-formatters'
import { durationMs, modelOf } from './trace-grid'

const toNum = (v: number | bigint | undefined | null) => (v == null ? 0 : typeof v === 'bigint' ? safeBigIntToNumber(v) : v)

export type TraceFacts = {
    provider?: string
    model?: string
    durationMs: number
    totalTokens: number
    inputTokens: number
    outputTokens: number
    cost: number
    pricedSpans: number
    unpricedSpans: number
    spanCount: number
    errorCount: number
    failed: boolean
    isEmbedding: boolean
}

const known = (v?: string) => (v && v !== 'unknown' ? v : undefined)

function rootOf(spans: Span[]): Span | undefined {
    return spans.find((s) => !s.parentSpanId || !spans.some((p) => p.spanId === s.parentSpanId))
}

export function traceFacts(trace: Trace | undefined, spans: Span[] | undefined): TraceFacts {
    const list = spans ?? []
    const summary = list.length > 0 ? extractTraceSummary(list) : null
    const root = rootOf(list)

    const model = known(summary?.model) || (trace ? modelOf(trace) : '') || undefined
    const rawProvider = known(summary?.provider) || trace?.provider || (model ? inferProviderFromModel(model) : undefined)
    const provider = rawProvider ? normalizeProviderId(rawProvider) : undefined

    const rowTotal = toNum(trace?.tokenBreakdown?.totalTokens)
    const rowIn = toNum(trace?.tokenBreakdown?.inputTokens)
    const rowOut = toNum(trace?.tokenBreakdown?.outputTokens)
    const spanErrors = list.filter((s) => isSpanError(s.statusCode)).length

    return {
        provider,
        model,
        durationMs: (trace ? durationMs(trace) : 0) || (summary ? summary.latency / 1_000_000 : 0),
        totalTokens: rowTotal || summary?.tokens.totalTokens || 0,
        inputTokens: rowTotal ? rowIn : summary?.tokens.inputTokens || 0,
        outputTokens: rowTotal ? rowOut : summary?.tokens.outputTokens || 0,
        cost: summary?.cost ?? trace?.totalCost ?? 0,
        pricedSpans: summary?.tokens.pricedSpans ?? (trace?.pricedSpanCount || (trace?.totalCost ? 1 : 0)),
        unpricedSpans: summary?.tokens.unpricedSpans ?? trace?.unpricedSpanCount ?? 0,
        spanCount: trace?.spanCount || list.length,
        errorCount: trace?.errorCount || spanErrors,
        failed: trace ? isSpanError(trace.status) : !!root && isSpanError(root.statusCode),
        isEmbedding:
            root?.spanName === 'gateway.embeddings' || (!!root && getAttr(root, 'gateway.command.type') === 'Embeddings'),
    }
}

/**
 * The trace's spans from the query the detail sheet already runs. Never
 * fetches on its own; it updates when the sheet's request lands.
 */
export function useCachedTraceSpans(traceId: string | undefined): Span[] | undefined {
    const { data } = useQuery({
        queryKey: ['trace-spans', traceId],
        queryFn: () => getTraceByID(traceId!),
        enabled: false,
    })
    return data
}
