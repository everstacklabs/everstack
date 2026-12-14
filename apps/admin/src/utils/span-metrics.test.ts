import { describe, it, expect } from 'vitest'
import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { getSpanTokens, getSpanPrice, getSpanCostDetails, getSpanCostUSD, getSpanTtftMs, isGenerationSpan } from './span-metrics'

// Minimal Span stub: the helpers only touch spanName + spanAttributes.
function span(spanName: string, attrs: Record<string, unknown>): Span {
  return { spanName, spanAttributes: attrs } as unknown as Span
}

it('preserves supplied USD amounts and leaves other currencies out of a dollar subtotal', () => {
  const amount = (attrs: Record<string, string>) => getSpanPrice(span('provider', attrs))?.cost
  expect(amount({ 'cost.actual_usd': '0', 'cost.estimated_usd': '0.25' })).toBe(0)
  expect(amount({ 'cost.actual_usd': '0.03', 'cost.estimated_usd': '0.25' })).toBe(0.03)
  expect(amount({ 'llm.cost.total': '7', 'llm.cost.currency': 'INR' })).toBeUndefined()
  expect(amount({ 'llm.cost.total': '.1', 'llm.cost.currency': ' usd ' })).toBe(0.1)
  expect(amount({ 'llm.cost_details': '{"total":99,"currency":"CAD"}', cost_usd: '0.15' })).toBe(0.15)
})

it('shows measured components without inventing a price or an absent component', () => {
  const read = (attrs: Record<string, string>) => getSpanCostDetails(span('provider', attrs))
  expect(read({ 'cost.input_usd': '0.01' })).toEqual({ input: 0.01, partial: false })
  expect(read({ 'llm.cost.output': '-1', 'llm.cost.input': 'oops' })).toEqual({ partial: false })
  expect(read({ 'llm.cost.input': '1', 'llm.cost.currency': 'EUR' })).toEqual({ partial: false })
  expect(read({ 'llm.cost_details': '{"input":0.1,"output":0.2,"total":0.3}' })).toMatchObject({
    input: 0.1, output: 0.2, cost: 0.3, partial: false,
  })
  expect(read({ 'cost.input_usd': '0', 'cost.output_usd': '.01', 'cost.estimated_usd': '0.01' })).toMatchObject({
    input: 0, output: 0.01, cost: 0.01, partial: false,
  })
  const free = read({ 'cost.actual_usd': '0', 'cost.input_usd': '0.05' })
  expect(free.cost).toBe(0)
  expect(free.input).toBeUndefined()
  expect(read({ 'cost.unpriced': 'true', 'cost.known_subtotal_usd': '.05' })).toMatchObject({ cost: 0.05, partial: true })
  expect(read({ 'cost.unpriced': 'true', 'cost.known_subtotal_usd': '0' })).toEqual({ partial: true })
})

it('keeps a measured zero and a missing legacy cost distinct', () => {
  const read = (details: string, attrs: Record<string, unknown> = {}) =>
    getSpanPrice(span('provider.legacy', { 'llm.cost_details': details, ...attrs }))?.cost
  expect(read('{"total":0.017,"currency":"USD"}')).toBe(0.017)
  expect(read('{"total":0}', { cost_usd: '1' })).toBe(0)
  expect(read('{"total":1}', { 'llm.cost.total': '0' })).toBe(0)
  for (const bad of ['{', '{}', '{"total":null}', '{"total":"1"}', '{"total":-1}']) {
    expect(read(bad)).toBeUndefined()
  }
})

describe('getSpanTokens', () => {
  it('reads a Claude Code llm_request span (bare keys + cache, no total)', () => {
    const s = span('claude_code.llm_request', {
      'span.type': 'llm_request',
      input_tokens: '1896',
      output_tokens: '8923',
      cache_read_tokens: '996379',
      cache_creation_tokens: '0',
    })
    const t = getSpanTokens(s)
    expect(t.input).toBe(1896 + 996379)
    expect(t.output).toBe(8923)
    expect(t.cacheRead).toBe(996379)
    expect(t.cacheWrite).toBe(0)
    // no explicit total key -> sum of components
    expect(t.total).toBe(1896 + 8923 + 996379)
  })

  it('reads a gateway provider span (native keys, explicit total wins)', () => {
    const s = span('provider.anthropic.chat', {
      'llm.tokens.input': '100',
      'llm.tokens.output': '50',
      'llm.tokens.total': '150',
    })
    const t = getSpanTokens(s)
    expect(t.input).toBe(100)
    expect(t.output).toBe(50)
    expect(t.total).toBe(150)
  })

  it('handles aggregate cache usage and explicit zero reads on write-only prompts', () => {
    const aggregate = {
      'llm.tokens.input': '100',
      'llm.tokens.cached': '80',
      'llm.tokens.cache_write': '60',
    }
    expect(getSpanTokens(span('gateway', aggregate))).toMatchObject({
      cacheRead: 20,
      cacheWrite: 60,
      total: 100,
    })
    expect(
      getSpanTokens(span('gateway', { ...aggregate, 'llm.tokens.cache_read': '0' })).cacheRead,
    ).toBe(0)
  })

  it('reads the OTel GenAI semconv', () => {
    const s = span('chat gpt-4o', {
      'gen_ai.usage.input_tokens': '10',
      'gen_ai.usage.output_tokens': '20',
    })
    expect(getSpanTokens(s).total).toBe(30)
  })

  it('preserves cache-only input, whole-number doubles and a measured zero over a stale alias', () => {
    expect(getSpanTokens(span('provider.test', {
      cache_read_tokens: '8', cache_creation_tokens: '9',
    }))).toMatchObject({ input: 17, cacheRead: 8, cacheWrite: 9 })
    expect(getSpanTokens(span('provider.test', {
      'llm.tokens.input': '42.0', 'llm.tokens.output': '0', 'gen_ai.usage.output_tokens': '100',
    }))).toMatchObject({ input: 42, output: 0, total: 42 })
  })

  it.each([
    { 'llm.tokens.input': '-1', 'llm.tokens.output': '5' },
    { 'llm.tokens.input': '3.5', 'llm.tokens.output': '5' },
    { 'llm.tokens.input': 'NaN', 'llm.tokens.output': '5' },
    { 'llm.tokens.input': '3', 'llm.tokens.cache_read': '4' },
    { 'llm.tokens.input': '10', 'llm.tokens.cache_write': '3', 'llm.tokens.cache_write_1h': '4' },
    { 'llm.tokens.input': '20', 'llm.tokens.cached': '2', 'llm.tokens.cache_write': '3' },
  ] as Record<string, string>[])('does not report partial counts for invalid usage %o', (attrs) => {
    expect(getSpanTokens(span('provider.test', attrs))).toMatchObject({ total: 0, invalid: true })
  })
})

describe('getSpanCostUSD', () => {
  it('prefers native cost then ingest-stamped cost.estimated_usd', () => {
    expect(getSpanCostUSD(span('x', { 'llm.cost.total': '0.42' }))).toBeCloseTo(0.42)
    expect(getSpanCostUSD(span('x', { 'cost.estimated_usd': '0.013' }))).toBeCloseTo(0.013)
    expect(getSpanCostUSD(span('x', {}))).toBe(0)
  })
})

describe('getSpanTtftMs', () => {
  it('normalises ns sources and accepts coding-agent ms', () => {
    expect(getSpanTtftMs(span('x', { 'llm.stream.time_to_first_token': '2000000' }))).toBe(2)
    expect(getSpanTtftMs(span('x', { ttft_ms: '36562' }))).toBe(36562)
    expect(getSpanTtftMs(span('x', {}))).toBe(0)
  })
})

describe('isGenerationSpan', () => {
  it('recognises generations across SDKs and rejects non-LLM spans', () => {
    expect(
      isGenerationSpan(span('claude_code.llm_request', { 'span.type': 'llm_request' })),
    ).toBe(true)
    expect(isGenerationSpan(span('provider.openai.chat', {}))).toBe(true)
    expect(isGenerationSpan(span('x', { 'observation.type': 'GENERATION' }))).toBe(true)
    expect(isGenerationSpan(span('gen_ai.chat', {}))).toBe(true)
    expect(isGenerationSpan(span('claude_code.tool', { 'span.type': 'tool' }))).toBe(false)
    expect(
      isGenerationSpan(span('claude_code.interaction', { 'span.type': 'interaction' })),
    ).toBe(false)
  })
})

describe('usage partitions and price provenance', () => {
  it('retains the one-hour write subset and provider-reported total', () => {
    expect(getSpanTokens(span('provider.test', {
      'llm.tokens.input': '15', 'llm.tokens.cache_write': '8', 'llm.tokens.cache_write_1h': '3',
      'llm.usage.total_tokens': '30',
    }))).toMatchObject({ input: 15, cacheWrite: 8, cacheWrite1h: 3, total: 30 })
  })

  it('never displays more reasoning, text or audio tokens than the call produced', () => {
    expect(getSpanTokens(span('provider.test', {
      'llm.tokens.output': '5', 'llm.tokens.reasoning': '6', 'llm.tokens.audio': '-1', 'llm.tokens.text': '8',
    }))).toMatchObject({ output: 5, reasoning: 0, audio: 0, text: 0 })
  })

  it('treats dotted cache tokens as part of GenAI input', () => {
    const tokens = getSpanTokens(
      span('chat', {
        'gen_ai.usage.input_tokens': '10000',
        'gen_ai.usage.output_tokens': '15',
        'gen_ai.usage.cache_read.input_tokens': '5000',
        'gen_ai.usage.cache_creation.input_tokens': '4000',
      }),
    )
    expect(tokens).toMatchObject({
      input: 10000,
      cacheRead: 5000,
      cacheWrite: 4000,
      total: 10015,
    })
  })
  it('prefers recorded cost over an old conflicting estimate, including a real zero', () => {
    expect(getSpanCostUSD(span('chat', { 'cost.estimated_usd': '8', cost_usd: '2' }))).toBe(2)
    expect(
      getSpanCostUSD(span('chat', { 'cost.estimated_usd': '8', 'gen_ai.usage.cost': '0' })),
    ).toBe(0)
    expect(getSpanCostUSD(span('chat', { 'llm.cost.total': 'NaN', cost_usd: '0.04' }))).toBe(
      0.04,
    )
  })
})
