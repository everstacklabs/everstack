import { expect, it, vi } from 'vitest'
import { renderToStaticMarkup } from 'react-dom/server'
import type { Span, SpanTreeNode } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { TraceCostBreakdown } from './trace-cost-breakdown'
import { aggregateTraceMetrics } from '@/utils/trace-summary'
import { traceCostJson, rollUpCosts, traceCacheSavings } from '@/utils/trace-cost'

vi.mock('@everstack/ui', () => ({
    ui: { Card: 'section', CardTitle: 'h1', CardHeader: 'header', CardContent: 'main' },
}))
vi.mock('@/components/layout/shell/list-empty', () => ({ ListEmpty: 'div' }))
vi.mock('@everstack/utils/functions/cn', () => ({ cn: (...s: unknown[]) => s.join(' ') }))
vi.mock('lucide-react', () => ({ DollarSign: 'i' }))
function span(id: string, name: string, value?: string, attr = 'llm.cost.total', parent = 'root'): Span {
    return {
        spanId: id,
        spanName: name,
        parentSpanId: id === 'root' ? '' : parent,
        spanAttributes: value == null ? { 'llm.tokens.input': '10' } : { [attr]: value },
    } as unknown as Span
}
const wrapper = span('root', 'gateway.chat', '0.05', 'cost.estimated_usd')
const call = span('a', 'provider.openai', '0.05')
const text = (spans: Span[]) =>
    renderToStaticMarkup(<TraceCostBreakdown spans={spans} />)
        .replace(/<[^>]+>/g, ' ')
        .replace(/\s+/g, ' ')

it.each([
    ['wrapper and provider', [wrapper, call], 0.05],
    ['response processing mirrors a sibling', [wrapper, call, span('response', 'gateway.response.process', '0.05')], 0.05],
    [
        'response processing between wrapper and call keeps the parent link',
        [wrapper, span('processing', 'gateway.response.process', '0.05'), span('a', 'provider.openai', '0.05', 'cost_usd', 'processing')],
        0.05,
    ],
    ['identical distinct retries', [wrapper, call, span('b', 'provider.openai', '0.05')], 0.1],
    ['fallback and winner', [call, span('b', 'provider.anthropic', '0.06')], 0.11],
    ['upstream cost only', [span('a', 'provider.openai', '0.05', 'cost_usd')], 0.05],
    ['explicit OTel cost', [span('a', 'gen_ai.chat', '0.06', 'gen_ai.usage.cost')], 0.06],
    ['only a wrapper was captured', [wrapper], 0.05],
    ['replayed span id', [call, call], 0.05],
    [
        'missing intermediate price',
        [wrapper, span('middle', 'router'), span('g', 'provider.llm', '0.06', 'cost_usd', 'middle')],
        0.06,
    ],
    ['independent branch without provider span', [wrapper, call, span('t', 'agent.turn.2', '0.03')], 0.08],
] as const)('%s: text, JSON and the trace header agree', (_, input, expected) => {
    const spans = [...input]
    expect(aggregateTraceMetrics(spans).totalCost).toBeCloseTo(expected, 8)
    expect(traceCostJson(spans).totalCost).toBeCloseTo(expected, 8)
    expect(Number(text(spans).match(/Total\s*\$([.0-9]+)/)?.[1])).toBeCloseTo(expected, 8)
})
it('keeps a known subtotal and identifies a missing price', () => {
    const spans = [wrapper, call, span('b', 'provider.unknown')]
    expect(aggregateTraceMetrics(spans)).toMatchObject({ pricedSpans: 1, unpricedSpans: 1 })
    expect(traceCostJson(spans).unpricedSpanIds).toEqual(['b'])
    expect(text(spans)).toContain('1 unpriced')
    expect(text(spans)).toContain('Subtotal')
})
it('retains a partial turn once when either or both calls are sampled out', () => {
    const turn = span('root', 'agent.turn.1')
    turn.spanAttributes['cost.known_subtotal_usd'] = '0.05'
    turn.spanAttributes['cost.unpriced'] = 'true'
    const missing = span('b', 'provider.unknown', 'true', 'cost.unpriced')
    for (const children of [[], [missing], [call], [call, missing]]) {
        const spans = [turn, ...children]
        expect(aggregateTraceMetrics(spans)).toMatchObject({
            totalCost: 0.05, pricedSpans: 1, unpricedSpans: 1, totalTokens: 10,
        })
        expect(text(spans)).toContain('Subtotal')
        expect(traceCostJson(spans).unpricedSpanIds).toEqual([children.includes(missing) ? 'b' : 'root'])
    }
    expect(aggregateTraceMetrics([span('root', 'gen_ai.chat'), call])).toMatchObject({
        totalCost: 0.05, pricedSpans: 1, unpricedSpans: 0, totalTokens: 10,
    })
    expect(aggregateTraceMetrics([wrapper, missing])).toMatchObject({ unpricedSpans: 0 })
})
it('keeps a malformed generation unpriced without summing part of its counts', () => {
    const malformed = span('bad', 'provider.unknown')
    malformed.spanAttributes['llm.tokens.cache_read'] = '12'
    expect(aggregateTraceMetrics([malformed])).toMatchObject({ totalTokens: 0, unpricedSpans: 1 })
    expect(traceCostJson([malformed]).unpricedSpanIds).toEqual(['bad'])
})
it('preserves explicit zero and positive sub-cent prices', () => {
    const free = span('a', 'provider.free', '0', 'cost_usd')
    free.spanAttributes['cost.estimated_usd'] = '0.2'
    expect(traceCostJson([free]).rows[0].cost).toBe(0)
    expect(text([free])).toContain('$0.00000')
    expect(text([span('a', 'provider.small', '0.0000003')])).toContain('&lt;$0.00001')
})
it('rolls up only attributable costs through the tree', () => {
    const $typeName = 'everstack.traces.v1.SpanTreeNode'
    const tree: SpanTreeNode = { $typeName, span: wrapper, children: [{ $typeName, span: call, children: [] }] }
    const totals = rollUpCosts(tree)
    expect(totals.get('root')).toBe(0.05)
    expect(totals.get('a')).toBe(0.05)
})

it('keeps the avoided estimate independent from actual spend and marks partial coverage', () => {
    const turn = span('root', 'agent.turn.0', '0.06', 'cost.savings_usd')
    const hit = span('a', 'gateway.chat.completion', '0.03', 'cost.savings_usd')
    const other = span('b', 'gateway.chat.completion', ' 0.03 ', 'cost.savings_usd')
    const missing = span('c', 'gateway.chat.completion', '1', 'cost.unpriced_cached_calls')
    const receipt = span('a', 'gateway.chat.completion', '0', 'cost.estimated_usd')
    const bad = span('bad', 'gateway.chat.completion', '-1', 'cost.savings_usd')
    const trace = [turn, receipt, hit, hit, other, missing, bad]
    expect(traceCacheSavings(trace)).toEqual({ status: 'partial', amount: 0.06 })
    expect(traceCostJson(trace).totalCost).toBe(0)
    expect(traceCacheSavings([turn, receipt, hit, other])).toEqual({ status: 'priced', amount: 0.06 })
    expect(traceCacheSavings([bad])).toEqual({ status: 'unavailable' })
    expect(traceCacheSavings([missing])).toEqual({ status: 'unpriced' })
    expect(traceCacheSavings([span('free', 'gateway.chat.completion', '0', 'cost.savings_usd')])).toEqual({ status: 'priced', amount: 0 })
    expect(traceCacheSavings([span('old', 'cache.get', '0.1', 'cache.savings')])).toEqual({ status: 'priced', amount: 0.1 })
})

it('prefers complete measurements on replays in either order', () => {
    const partial = span('r', 'agent.turn.1', '0.03', 'cost.known_subtotal_usd')
    Object.assign(partial.spanAttributes, { 'cost.unpriced': 'true', 'llm.tokens.input': '10', 'llm.tokens.output': '2' })
    for (const evidence of [{}, { 'llm.tokens.input': '-1' }, { 'llm.tokens.total': '12' }]) {
        const full = span('r', 'agent.turn.1', '0.05', 'cost_usd')
        Object.assign(full.spanAttributes, evidence)
        for (const copies of [[partial, full], [full, partial]]) {
            expect(aggregateTraceMetrics(copies)).toMatchObject({
                totalCost: 0.05, pricedSpans: 1, unpricedSpans: 0, totalTokens: 12, inputTokens: 10, outputTokens: 2,
            })
            expect(text(copies)).not.toContain('Subtotal')
        }
    }
})
