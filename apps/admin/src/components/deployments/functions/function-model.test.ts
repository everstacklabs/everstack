import { describe, expect, it } from 'vitest'
import type { FunctionRun } from '@/server/functions'
import {
  agentsThatCall,
  buildInput,
  errorMeaning,
  failingSummary,
  maskHeader,
  maskSecret,
  parseSchemaText,
  renamedFunction,
  reviewStoredInput,
  rowsToSchema,
  runState,
  runTicks,
  schemaToRows,
  signatureParams,
  sortFailingFirst,
  tryFields,
  withFunction,
  withoutFunction,
} from './function-model'

const schema = {
  type: 'object',
  properties: {
    customer_id: { type: 'string', description: 'The customer' },
    limit: { type: 'integer' },
    include_orders: { type: 'boolean' },
  },
  required: ['customer_id'],
}

function run(success: boolean, startedAtMs: number, extra: Partial<FunctionRun> = {}): FunctionRun {
  return {
    id: `r${startedAtMs}`,
    functionId: 'f1',
    source: 'tool',
    startedAtMs,
    durationMs: 10,
    success,
    errorType: success ? '' : 'execution_error',
    errorMessage: success ? '' : 'webhook returned status 502: Bad Gateway',
    inputPreview: '{}',
    outputPreview: '',
    ...extra,
  }
}

describe('agent tool lists', () => {
  const fn = { id: 'fn-1', name: 'lookup_customer' }

  it('adds the function by name and keeps every other tool in order', () => {
    const tools = ['web_search', 'mcp__github__create_issue', 'get_order_history']
    expect(withFunction(tools, fn)).toEqual(['web_search', 'mcp__github__create_issue', 'get_order_history', 'lookup_customer'])
    // The input list is not mutated: the write must start from a fresh copy.
    expect(tools).toEqual(['web_search', 'mcp__github__create_issue', 'get_order_history'])
  })

  it('does not add it twice, whether held by name or by id', () => {
    expect(withFunction(['lookup_customer', 'bash'], fn)).toEqual(['lookup_customer', 'bash'])
    expect(withFunction(['fn-1', 'bash'], fn)).toEqual(['fn-1', 'bash'])
  })

  it('takes away only this function, by name and by id, keeping the rest', () => {
    expect(withoutFunction(['bash', 'lookup_customer', 'web_search', 'fn-1', 'lookup_customer_v2'], fn)).toEqual([
      'bash',
      'web_search',
      'lookup_customer_v2',
    ])
  })

  it('taking away the last tool gives an empty list (the wrapper then sends clear_tools)', () => {
    expect(withoutFunction(['lookup_customer'], fn)).toEqual([])
  })

  it('renames in place without touching other tools or duplicating', () => {
    expect(renamedFunction(['bash', 'old_name', 'web_search'], 'old_name', 'new_name')).toEqual(['bash', 'new_name', 'web_search'])
    expect(renamedFunction(['old_name', 'new_name'], 'old_name', 'new_name')).toEqual(['new_name'])
  })

  it('finds the agents that can call a function', () => {
    const agents = [
      { name: 'a', tools: ['lookup_customer'] },
      { name: 'b', tools: ['bash'] },
      { name: 'c', tools: ['fn-1'] },
      { name: 'd', tools: [] as string[] },
    ]
    expect(agentsThatCall(agents, fn).map((a) => a.name)).toEqual(['a', 'c'])
  })
})

describe('inputs', () => {
  it('reads the signature in order with optional marks', () => {
    expect(signatureParams(schema)).toEqual([
      { name: 'customer_id', optional: false },
      { name: 'limit', optional: true },
      { name: 'include_orders', optional: true },
    ])
    expect(signatureParams({})).toEqual([])
  })

  it('round-trips simple schemas through rows', () => {
    const rows = schemaToRows(schema)
    expect(rows).toEqual([
      { name: 'customer_id', type: 'string', required: true, description: 'The customer' },
      { name: 'limit', type: 'integer', required: false, description: '' },
      { name: 'include_orders', type: 'boolean', required: false, description: '' },
    ])
    expect(rowsToSchema(rows!)).toEqual(schema)
  })

  it('refuses rows for schemas rows cannot hold, so nothing is dropped', () => {
    expect(schemaToRows({ type: 'object', properties: { a: { type: 'string', enum: ['x'] } } })).toBeNull()
    expect(schemaToRows({ type: 'object', properties: { a: { type: 'object' } } })).toBeNull()
    expect(schemaToRows({ type: 'object', properties: {}, additionalProperties: false })).toBeNull()
    expect(schemaToRows({})).toEqual([])
  })

  it('validates schema text before save', () => {
    expect(parseSchemaText('{').ok).toBe(false)
    expect(parseSchemaText('[]').ok).toBe(false)
    expect(parseSchemaText('{"type":"string"}').ok).toBe(false)
    expect(parseSchemaText('{"type":"object","required":"a"}').ok).toBe(false)
    expect(parseSchemaText('{"type":"object","properties":{"a":{"type":"string"}}}').ok).toBe(true)
  })
})

describe('Try it input', () => {
  const fields = tryFields(schema)

  it('builds typed input and leaves blank optional fields out', () => {
    expect(buildInput(fields, { customer_id: 'cus_1', limit: '5', include_orders: 'true' })).toEqual({
      ok: true,
      input: { customer_id: 'cus_1', limit: 5, include_orders: true },
    })
    expect(buildInput(fields, { customer_id: 'cus_1', limit: '', include_orders: 'false' })).toEqual({
      ok: true,
      input: { customer_id: 'cus_1', include_orders: false },
    })
  })

  it('says what is wrong instead of sending', () => {
    expect(buildInput(fields, { customer_id: '', limit: '', include_orders: 'false' })).toEqual({ ok: false, error: 'customer_id is required.' })
    expect(buildInput(fields, { customer_id: 'x', limit: '2.5', include_orders: 'false' }).ok).toBe(false)
  })
})

describe('reviewing a stored input', () => {
  it('offers a complete, valid input back', () => {
    expect(reviewStoredInput('{"customer_id":"cus_8QhT2","limit":5}', schema)).toEqual({
      status: 'ok',
      values: { customer_id: 'cus_8QhT2', limit: '5', include_orders: 'false' },
    })
  })

  it('treats a cut-short preview as incomplete (the recorder cuts at 2,000 bytes with no marker)', () => {
    expect(reviewStoredInput('{"customer_id":"cus_8QhT2","no', schema)).toEqual({ status: 'incomplete' })
    expect(reviewStoredInput('{"customer_id":"x"} [truncated]', schema)).toEqual({ status: 'incomplete' })
  })

  it('rejects input that does not fit the function today', () => {
    expect(reviewStoredInput('{"limit":5}', schema).status).toBe('invalid')
    expect(reviewStoredInput('{"customer_id":7}', schema).status).toBe('invalid')
    expect(reviewStoredInput('{"customer_id":"x","dropped":1}', schema).status).toBe('invalid')
    expect(reviewStoredInput('[1,2]', schema).status).toBe('invalid')
  })
})

describe('run state', () => {
  it('lays out ticks oldest to newest with blanks for missing runs', () => {
    expect(runTicks([run(false, 3), run(true, 2), run(true, 1)], 5)).toEqual(['none', 'none', 'ok', 'ok', 'bad'])
  })

  it('is failing when the newest run failed, since the start of the streak', () => {
    const s = runState([run(false, 30), run(false, 20), run(true, 10)], true, 20)
    expect(s.failing).toBe(true)
    expect(s.failStreak).toBe(2)
    expect(s.failingSinceMs).toBe(20)
    expect(s.lastWorked?.startedAtMs).toBe(10)
    expect(s.lastFailed?.startedAtMs).toBe(30)
    expect(s.streakFillsWindow).toBe(false)
  })

  it('is not failing when switched off, or when the newest run worked', () => {
    expect(runState([run(false, 30)], false, 20).failing).toBe(false)
    expect(runState([run(true, 30), run(false, 20)], true, 20).failing).toBe(false)
    expect(runState([], true, 20).failing).toBe(false)
    expect(runState(undefined, true, 20).loading).toBe(true)
  })

  it('knows when every run in a full window failed', () => {
    const all = Array.from({ length: 20 }, (_, i) => run(false, 100 - i))
    expect(runState(all, true, 20).streakFillsWindow).toBe(true)
  })

  it('sorts failing functions first and keeps the rest in order', () => {
    expect(sortFailingFirst(['a', 'b', 'c', 'd'], (x) => x === 'c' || x === 'd')).toEqual(['c', 'd', 'a', 'b'])
  })
})

describe('words', () => {
  it('summarises one failing function with who can call it', () => {
    expect(failingSummary([{ name: 'get_order_history', streak: 6, fillsWindow: false, agents: ['support-triage'] }])).toEqual({
      lead: 'get_order_history is failing.',
      rest: ' Its last 6 runs returned an error. support-triage is the only agent that can call it.',
    })
    expect(failingSummary([])).toBeNull()
  })

  it('reads common failures', () => {
    expect(errorMeaning({ errorType: 'execution_error', errorMessage: 'webhook returned status 502: Bad Gateway' })).toMatch(/HTTP 502/)
    expect(errorMeaning({ errorType: 'timeout', errorMessage: 'context deadline exceeded' })).toMatch(/time limit/)
    expect(errorMeaning({ errorType: 'executor_error', errorMessage: 'dial tcp: lookup x.invalid: no such host' })).toMatch(/could not reach/)
    expect(errorMeaning({ errorType: 'execution_error', errorMessage: 'boom' })).toBeNull()
  })

  it('masks secrets, showing a tail only for long values', () => {
    expect(maskSecret('short')).toBe('••••••••')
    const longValue = 'fixture-' + 'x'.repeat(20) + '4f2a'
    expect(maskSecret(longValue)).toBe('••••••••4f2a')
    expect(maskHeader(`Bearer ${longValue}`)).toBe('Bearer ••••••••4f2a')
    expect(maskHeader('Bearer abc')).toBe('Bearer ••••••••')
  })
})

describe('midSentence', () => {
  it('lowercases a word but keeps acronyms', async () => {
    const { midSentence } = await import('./function-model')
    expect(midSentence('An agent')).toBe('an agent')
    expect(midSentence('API or console')).toBe('API or console')
  })
})
