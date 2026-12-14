import type { Span, SpanTreeNode } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { getAttr } from './traces-common'
import { getSpanPrice, getSpanTokens, isGenerationSpan } from './span-metrics'

// Spans carry the same measurement at several levels (turn, gateway and
// provider). Keep the deepest measurement on each branch independently.
// IDs identify replays. Neither the amount nor the model identifies a call.
function contributions(spans: Span[], measured: (span: Span) => boolean): Span[] {
    const byId = new Map<string, Span>()
    const anonymous: Span[] = []
    // Response processing can connect a provider to its wrapper. Its own
    // measurements mirror the request, so only retain the parent link.
    const contributes = (s: Span) => s.spanName !== 'gateway.response.process' && measured(s)
    for (const span of spans) {
        if (!span.spanId) {
            anonymous.push(span)
        } else {
            const previous = byId.get(span.spanId)
            if (!previous || (!contributes(previous) && contributes(span))) byId.set(span.spanId, span)
        }
    }
    const candidates = [...byId.values(), ...anonymous].filter(contributes)
    const parents = new Set<Span>()
    for (const span of candidates) {
        let parent = byId.get(span.parentSpanId)
        while (parent && parent !== span && !parents.has(parent)) {
            parents.add(parent)
            parent = byId.get(parent.parentSpanId)
        }
    }
    return candidates.filter((span) => !parents.has(span))
}

export function traceTokenSpans(spans: Span[]): Span[] {
    return contributions(spans, (span) => {
        if (getAttr(span, 'usage.included') === 'false') return false
        const tokens = getSpanTokens(span)
        return tokens.total > 0 || tokens.invalid === true || getAttr(span, 'cost.unpriced') === 'true'
    })
}

export function traceCostJson(spans: Span[]) {
    const priced = contributions(spans, (s) => getAttr(s, 'cost.included') !== 'false' && getSpanPrice(s) !== undefined)
    const rows = priced
        .map((span) => {
            const price = getSpanPrice(span)!
            return {
                spanId: span.spanId,
                name: span.spanName,
                observationType: getAttr(span, 'observation.type') || null,
                cost: price.cost,
                source: price.source,
                model: getAttr(span, 'cost.model') || null,
                provider: getAttr(span, 'cost.provider') || null,
                rateVersion: getAttr(span, 'cost.rate_version') || null,
            }
        })
        .sort((a, b) => b.cost - a.cost)
    const byId = new Map(spans.filter((s) => s.spanId).map((s) => [s.spanId, s]))
    const covered = new Set(priced.filter((s) => s.spanId).map((span) => span.spanId))
    const unpricedSpanIds: string[] = []
    for (const call of traceTokenSpans(spans)) {
        if (getSpanPrice(call)) continue
        if (!isGenerationSpan(call) && !call.spanName.startsWith('agent.turn.') && !getAttr(call, 'cost.unpriced'))
            continue
        // A sampled-out price may be present only on this call's wrapper.
        let cursor: Span | undefined = call
        const seen = new Set<Span>()
        while (cursor && !covered.has(cursor.spanId) && !seen.has(cursor)) {
            seen.add(cursor)
            cursor = byId.get(cursor.parentSpanId)
        }
        if (!cursor || !covered.has(cursor.spanId)) unpricedSpanIds.push(call.spanId)
    }
    return {
        totalCost: rows.reduce((sum, row) => sum + row.cost, 0),
        rows,
        unpricedSpanIds,
    }
}

// A tree node shows the sum of contributions below it, including its own
// only when it was selected as a source of cost.
export function rollUpCosts(root: SpanTreeNode | null | undefined): Map<string, number> {
    const totals = new Map<string, number>()
    if (!root) return totals
    const nodes: SpanTreeNode[] = [root]
    const spans: Span[] = []
    for (const node of nodes) {
        if (node.span) spans.push(node.span)
        for (const child of node.children ?? []) nodes.push(child)
    }
    const prices = new Map(traceCostJson(spans).rows.map((row) => [row.spanId, row.cost]))
    const seen = new Set<string>()
    const amounts = new Map<SpanTreeNode, number>()
    for (const node of nodes.reverse()) {
        if (!node.span) continue
        const id = node.span.spanId
        let total = seen.has(id) ? undefined : prices.get(id)
        if (total != null) seen.add(id)
        for (const child of node.children ?? []) {
            const childTotal = amounts.get(child)
            if (childTotal != null) total = (total ?? 0) + childTotal
        }
        if (total == null) continue
        amounts.set(node, total)
        totals.set(id, (totals.get(id) ?? 0) + total)
    }
    return totals
}

/** Use the same threshold in every trace view. Never round a positive amount to zero. */
export function formatTraceCost(cost: number): string {
    if (!Number.isFinite(cost) || cost < 0) return 'Unavailable'
    if (cost > 0 && cost < 0.00001) return '<$0.00001'
    return `$${cost.toFixed(5)}`
}
