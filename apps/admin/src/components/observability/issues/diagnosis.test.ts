import { describe, expect, it } from 'vitest'
import { diagnosisActionTarget, inlineCodeSegments, plainDiagnosisText, spanChain } from './diagnosis'

describe('inlineCodeSegments', () => {
  it('marks paired backticks as code', () => {
    expect(inlineCodeSegments('OpenAI rejected the model `gpt-5.2-codex`')).toEqual([
      { code: false, text: 'OpenAI rejected the model ' },
      { code: true, text: 'gpt-5.2-codex' },
    ])
    expect(inlineCodeSegments('`a` asked for `b`.')).toEqual([
      { code: true, text: 'a' },
      { code: false, text: ' asked for ' },
      { code: true, text: 'b' },
      { code: false, text: '.' },
    ])
  })

  it('keeps an unpaired backtick as written', () => {
    expect(inlineCodeSegments('a stray ` here')).toEqual([{ code: false, text: 'a stray ` here' }])
    expect(inlineCodeSegments('`key` and a stray ` after')).toEqual([
      { code: true, text: 'key' },
      { code: false, text: ' and a stray ` after' },
    ])
  })

  it('does not treat an empty pair as code', () => {
    expect(inlineCodeSegments('nothing `` inside')).toEqual([{ code: false, text: 'nothing `` inside' }])
  })

  it('returns nothing for empty text and the text itself without backticks', () => {
    expect(inlineCodeSegments('')).toEqual([])
    expect(inlineCodeSegments('plain')).toEqual([{ code: false, text: 'plain' }])
  })
})

describe('plainDiagnosisText', () => {
  it('drops paired backticks only', () => {
    expect(plainDiagnosisText('Prompts are too long for `claude-sonnet-5`')).toBe('Prompts are too long for claude-sonnet-5')
    expect(plainDiagnosisText('a stray ` stays')).toBe('a stray ` stays')
  })
})

describe('diagnosisActionTarget', () => {
  it('maps each known kind', () => {
    expect(diagnosisActionTarget({ kind: 'change_agent_model', params: { agent_id: 'agt_1', agent_name: 'support' } })).toEqual({
      type: 'agent',
      agentId: 'agt_1',
    })
    expect(diagnosisActionTarget({ kind: 'gateway_fallback', params: {} })).toEqual({ type: 'gateway_fallback' })
    expect(diagnosisActionTarget({ kind: 'guardrails' })).toEqual({ type: 'guardrails' })
    expect(diagnosisActionTarget({ kind: 'provider_keys', params: { provider: 'openai' } })).toEqual({ type: 'provider_keys' })
    expect(diagnosisActionTarget({ kind: 'external', params: { url: 'https://platform.openai.com/settings' } })).toEqual({
      type: 'external',
      href: 'https://platform.openai.com/settings',
    })
  })

  it('hides unknown kinds, an agent action without an agent, and links that are not https', () => {
    expect(diagnosisActionTarget({ kind: 'open_portal', params: {} })).toBeNull()
    expect(diagnosisActionTarget({ kind: 'change_agent_model', params: { agent_name: 'support' } })).toBeNull()
    expect(diagnosisActionTarget({ kind: 'external', params: { url: 'javascript:alert(1)' } })).toBeNull()
    expect(diagnosisActionTarget({ kind: 'external', params: { url: 'http://example.com' } })).toBeNull()
    expect(diagnosisActionTarget({ kind: 'external', params: { url: '/relative' } })).toBeNull()
    expect(diagnosisActionTarget({ kind: 'external', params: {} })).toBeNull()
  })
})

describe('spanChain', () => {
  const crumb = (spanId: string, parentSpanId: string, name: string, statusCode = '', statusMessage = '') => ({
    spanId,
    parentSpanId,
    name,
    statusCode,
    statusMessage,
  })
  const provider = 'openai returned 404: The model `gpt-5.2-codex` does not exist or you do not have access to it.'

  it('says a parent passed the error up from the span it came from, across a span with no message', () => {
    const rows = spanChain([
      crumb('a', '', 'agents.turn.stream'),
      crumb('b', 'a', 'agent.session', 'ERROR', `LLM call failed: ${provider}`),
      crumb('c', 'b', 'agent.turn.1'),
      crumb('d', 'c', 'provider.openai.chat', 'STATUS_CODE_ERROR', provider),
    ])
    expect(rows.map((r) => r.state)).toEqual(['unset', 'error', 'unset', 'error'])
    expect(rows[1]!.passedUpFrom).toBe('provider.openai.chat')
    expect(rows[3]!.passedUpFrom).toBeUndefined()
  })

  it('names the deepest source when the error passes through several spans', () => {
    const rows = spanChain([
      crumb('a', '', 'agent.session', 'ERROR', `LLM call failed: ${provider}`),
      crumb('b', 'a', 'agent.turn.1', 'ERROR', provider),
      crumb('c', 'b', 'provider.openai.chat', 'ERROR', provider),
    ])
    expect(rows[0]!.passedUpFrom).toBe('provider.openai.chat')
    expect(rows[1]!.passedUpFrom).toBe('provider.openai.chat')
  })

  it('ignores spans without a message, unrelated errors and spans outside its subtree', () => {
    const rows = spanChain([
      crumb('a', '', 'agent.session', 'ERROR', 'tool failed: timeout'),
      crumb('b', 'a', 'tool.search', 'ERROR', ''),
      crumb('c', 'a', 'tool.fetch', 'ERROR', 'connection refused'),
      crumb('x', 'elsewhere', 'other.root', 'ERROR', 'timeout'),
    ])
    expect(rows[0]!.passedUpFrom).toBeUndefined()
  })

  it('reads OK spans and survives a parent loop', () => {
    const rows = spanChain([
      crumb('a', 'b', 'one', 'OK'),
      crumb('b', 'a', 'two', 'ERROR', 'boom'),
    ])
    expect(rows.map((r) => r.state)).toEqual(['ok', 'error'])
    expect(rows[1]!.passedUpFrom).toBeUndefined()
  })
})
