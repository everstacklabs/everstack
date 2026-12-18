import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import { aggregateTraceMetrics } from '@/utils/trace-summary'
import { traceTokenBreakdown } from '@/utils/trace-tokens'
import { TraceTokenBreakdown } from './trace-token-breakdown'

function call(id: string, attrs: Record<string, string>, parent = 'turn'): Span {
  return { spanId: id, spanName: id === 'turn' ? 'agent.turn.1' : 'provider.test', parentSpanId: parent, spanAttributes: attrs } as Span
}

const render = (spans: Span[]) => renderToStaticMarkup(<TraceTokenBreakdown spans={spans} />)
  .replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ')

const a = call('a', {
  'llm.tokens.input': '100', 'llm.tokens.output': '20', 'llm.tokens.cached': '60',
  'llm.tokens.cache_write': '40', 'llm.tokens.cache_write_1h': '15', 'llm.tokens.reasoning': '4',
  'llm.tokens.audio': '3', 'llm.tokens.text': '13', 'llm.tokens.per_message': '[10, 90]',
  'llm.tokens.prompt_details': '{"cache_read_tokens": 20}',
})
const b = call('b', {
  input_tokens: '10', cache_read_tokens: '7', cache_creation_tokens: '3',
  'cache_creation.ephemeral_1h_input_tokens': '1', output_tokens: '9', reasoning_tokens: '2',
})

it('reports all selected calls in the tokens panel and JSON breakdown, including unsplit usage', () => {
  const spans = [call('turn', { 'llm.tokens.input': '120', 'llm.tokens.output': '29' }, ''), a, b, a,
    call('c', { 'llm.usage.total_tokens': '45' })]
  const { singleSpan, breakdown } = traceTokenBreakdown(spans)
  expect(singleSpan).toBeUndefined()
  expect(breakdown).toMatchObject({
    inputTokens: 120, outputTokens: 29, totalTokens: 194, unsplitTokens: 45, freshInputTokens: 50,
    cacheReadTokens: 27, cacheWriteTokens: 43, cacheWrite1hTokens: 16, reasoningTokens: 6,
    audioTokens: 3, textTokens: 13, otherOutputTokens: 7, perMessageTokens: [], promptDetails: null,
  })
  expect(aggregateTraceMetrics(spans)).toMatchObject({ inputTokens: 120, outputTokens: 29, totalTokens: 194 })
  const text = render(spans)
  for (const label of ['Cache reads', '27 tokens', 'Cache writes', '43 tokens', '16 tokens', '6 tokens',
    'Fresh input', '50 tokens', 'Unsplit', '45 tokens', 'Other output', '7 tokens']) expect(text).toContain(label)
  expect(text).not.toContain('Per-message')
})

it('shows single-call details once and never renders a negative or invalid share', () => {
  const { singleSpan, breakdown } = traceTokenBreakdown([a, a])
  expect(singleSpan).toBe(a)
  expect(breakdown.perMessageTokens).toEqual([10, 90])
  expect(breakdown.promptDetails).toEqual({ cache_read_tokens: 20 })
  expect(render([a])).toContain('Per-message')
  const invalid = call('bad', { 'llm.tokens.input': '5', 'llm.tokens.cache_read': '30' })
  const conflict = call('conflict', { 'llm.tokens.output': '4', 'llm.tokens.total': '1', 'llm.tokens.reasoning': '50', 'llm.tokens.per_message': '[0,0]' })
  expect(traceTokenBreakdown([invalid, conflict]).breakdown).toMatchObject({
    invalidSpans: 1, inconsistentTotals: 1, reasoningTokens: 0, totalTokens: 1,
  })
  const markup = renderToStaticMarkup(<TraceTokenBreakdown spans={[conflict]} />)
  expect(markup).not.toMatch(/(?:NaN|Infinity|width:-|width:\d{4,}%)/)
  expect(markup).toContain('disagree')
})
