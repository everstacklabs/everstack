import type { Span } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { expect, it } from 'vitest'
import { traceModelName } from './extract-provider-name'
import { extractTraceSummary, findPrimaryProviderSpan } from './trace-summary'

function call(id: string, status: string, second: number, attrs: Record<string, string>) {
  return { spanId: id, spanName: 'provider.test', statusCode: status, timestamp: { seconds: BigInt(second), nanos: 0 }, spanAttributes: attrs } as Span
}

it('prefers the answering generation over stale routing fields', () => {
  const row = { llmModel: 'answered', servedModel: 'attempted', requestedModel: 'configured' }
  expect(traceModelName(row)).toBe('answered')
  expect(traceModelName({ ...row, llmModel: '' })).toBe('attempted')
})

it('labels a multi-attempt subtotal with the serving identity and retains the failed attempt cost', () => {
  const stale = call('z', 'STATUS_CODE_ERROR', 2, { 'llm.provider': 'openai', 'llm.model': 'failed', cost_usd: '0.02' })
  const served = call('a', 'Ok', 1, {
    provider: 'zhipu', 'gen_ai.system': 'anthropic', 'gen_ai.request.model': 'configured',
    'gen_ai.response.model': 'glm-4.7', cost_usd: '0.03',
  })
  for (const spans of [[stale, served], [served, stale]]) {
    expect(extractTraceSummary(spans)).toMatchObject({ model: 'glm-4.7', provider: 'zhipu', cost: 0.05, status: 'OK' })
  }
})

it('uses the latest successful generation with identity even when spans are unordered', () => {
  const old = call('z', 'Ok', 1, { 'llm.request.model': 'old' })
  const later = call('a', 'Ok', 2, { 'model.served': 'later' })
  const last = call('b', 'Unset', 2, { 'llm.response.model': 'last' })
  const tool = call('zz', 'Ok', 3, { 'observation.type': 'GENERATION' })
  tool.spanName = 'tool.run'
  expect(findPrimaryProviderSpan([old, last, tool, later])).toBe(last)
  expect(extractTraceSummary([later, old])).toMatchObject({ model: 'later' })
})
