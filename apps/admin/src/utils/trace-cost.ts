import type { Span, SpanTreeNode } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { getAttr } from './traces-common'
import { getSpanModelName } from './extract-provider-name'
import { getSpanPrice, getSpanTokens, isGenerationSpan } from './span-metrics'
import { tracePrice } from './trace-price'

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
    const parents = ancestors(candidates, byId)
    return candidates.filter((span) => !parents.has(span))
}

function ancestors(candidates: Span[], byId: Map<string, Span>) {
    const parents = new Set<Span>()
    for (const span of candidates) {
        let parent = byId.get(span.parentSpanId)
        while (parent && parent !== span && !parents.has(parent)) {
            parents.add(parent)
            parent = byId.get(parent.parentSpanId)
        }
    }
    return parents
}

// The cache lookup and the request with the avoided amount can be
// different spans. Keep this estimate out of reported model spend.
export function traceCacheSavings(spans: Span[]) {
    const amount = (s: Span) => {
        const raw = String(getAttr(s, 'cost.savings_usd') ?? '').trim() || String(getAttr(s, 'cache.savings') ?? '').trim()
        const value = Number(raw)
        return raw && Number.isFinite(value) && value >= 0 ? value : undefined
    }
    const hits = contributions(spans, (s) => amount(s) !== undefined)
    const missing = spans.some((s) => s.spanName !== 'gateway.response.process' && Number(getAttr(s, 'cost.unpriced_cached_calls')) > 0)
    return tracePrice({
        totalCost: hits.reduce((sum, s) => sum + amount(s)!, 0),
        pricedSpanCount: hits.length,
        unpricedSpanCount: missing ? 1 : 0,
    })
}

export function traceTokenSpans(spans: Span[]): Span[] {
    return contributions(spans, (span) => {
        if (getAttr(span, 'usage.included') === 'false') return false
        const tokens = getSpanTokens(span)
        return tokens.total > 0 || tokens.invalid === true || tokens.invalidTotal === true
    })
}

function partial(span: Span) {
    return String(getAttr(span, 'cost.unpriced')) === 'true'
}

// An incomplete aggregate retains its known subtotal when all its priced
// child spans are absent. It must never price the remaining calls.
function knownAmount(span: Span) {
    const price = getSpanPrice(span)
    if (price || !partial(span)) return price
    const source = 'cost.known_subtotal_usd'
    const cost = Number(getAttr(span, source))
    return Number.isFinite(cost) && cost > 0 ? { cost, source } : undefined
}

export function traceCostJson(spans: Span[]) {
    const priced = contributions(spans, (s) => getAttr(s, 'cost.included') !== 'false' && knownAmount(s) !== undefined)
    const rows = priced
        .map((span) => {
            const price = knownAmount(span)!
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
    const parents = ancestors(priced, byId)
    const tokenSpans = new Set(traceTokenSpans(spans))
    const amounts = new Set(priced.filter((s) => s.spanId).map((s) => s.spanId))
    const missing = contributions(spans, (s) => {
        if (getAttr(s, 'cost.unpriced_included') === 'false') return false
        if (partial(s)) return true
        // A sampled-out provider can have tokens only on its parent, or a
        // replay can carry the price on a second copy of the same span.
        if (!tokenSpans.has(s) || parents.has(s) || amounts.has(s.spanId) || getSpanPrice(s)) return false
        return isGenerationSpan(s) || s.spanName.startsWith('agent.turn.') || Boolean(getSpanModelName(s))
    })
    const covered = new Set(priced.filter((s) => s.spanId && !partial(s)).map((s) => s.spanId))
    const unpricedSpanIds: string[] = []
    for (const call of missing) {
        let parent = byId.get(call.parentSpanId)
        const seen = new Set<Span>()
        while (parent && !covered.has(parent.spanId) && !seen.has(parent)) {
            seen.add(parent)
            parent = byId.get(parent.parentSpanId)
        }
        if (!parent || !covered.has(parent.spanId)) unpricedSpanIds.push(call.spanId)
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

export { formatTraceCost } from './trace-price'
