import { structToText } from '@/lib/evaluation-template'
import { readable } from './results'
import { describe, it, expect } from 'vitest'
import {
  completeCapture,
  exampleFromTrace,
  traceReference,
  question,
} from './trace-example'

const turns = [
  { role: 'system', content: 'Answer from policy.' },
  { role: 'user', content: 'Question 1' },
  { role: 'assistant', content: 'Reply 1' },
  { role: 'user', content: 'Question 2' },
]
const answer = { role: 'assistant', content: 'Reply 2' }
const choices = [
  { index: 0, finish_reason: 'stop', message: answer },
  { index: 1, message: { role: 'assistant', content: 'Alternative' } },
]
const sample = {
  traceId: 't',
  traceInput: JSON.stringify(turns),
  traceOutput: JSON.stringify(choices),
  llmModel: '',
  servedModel: 'actual',
  requestedModel: 'asked',
  provider: 'internal',
  totalCost: 0.1,
}
describe('examples from trace captures', () => {
  it('leads with the last user prompt, stores all turns and copies the reviewed answer only by request', () => {
    expect(question(sample.traceInput)).toBe('Question 2')
    const inputOnly = exampleFromTrace(sample, false)
    expect(inputOnly).toEqual({
      input: { messages: turns },
      metadata: { model: 'actual', provider: 'internal', totalCost: '0.1' },
      sourceTraceId: 't',
      expectedOutput: undefined,
    })
    expect(exampleFromTrace(sample, true).expectedOutput).toEqual(answer)
    expect(traceReference(JSON.stringify({ choices }))).toEqual(answer)
    expect(traceReference(JSON.stringify([...turns, answer]))).toEqual(answer)
  })
  it('previews and renders text blocks as the same answer as the gateway', () => {
    const content = [
      { type: 'text', text: 'Refunds take ' },
      { type: 'text', text: '7 days.' },
    ]
    const response = traceReference(
      JSON.stringify([{ index: 0, message: { role: 'assistant', content } }]),
    )
    expect(structToText(response)).toBe('Refunds take 7 days.')
    expect(readable(response)).toBe('Refunds take 7 days.')
    expect(question(JSON.stringify([{ role: 'user', content }]))).toBe(
      'Refunds take 7 days.',
    )
    const mixed = {
      role: 'assistant',
      content: [...content, { type: 'image_url', image_url: 'x' }],
    }
    expect(structToText(mixed)).toContain('image_url')
  })
  it('retains structured and primitive outputs and tool calls', () => {
    expect(traceReference('false')).toEqual({ content: 'false' })
    expect(traceReference('0')).toEqual({ content: '0' })
    expect(traceReference('plain text')).toEqual({ content: 'plain text' })
    expect(traceReference('{"decision":"approve"}')).toEqual({
      decision: 'approve',
    })
    expect(
      traceReference(
        '[{"type":"text","text":"one"},{"type":"text","text":"two"}]',
      ),
    ).toEqual({
      content: [
        { type: 'text', text: 'one' },
        { type: 'text', text: 'two' },
      ],
    })
    const tool = { role: 'assistant', tool_calls: [{ name: 'lookup' }] }
    expect(traceReference(JSON.stringify([{ message: tool }]))).toEqual(tool)
  })
  it('resolves missing bodies from trace and root span, and rejects missing input', () => {
    const missing = { ...sample, traceInput: '', traceOutput: '' }
    expect(() => exampleFromTrace(missing, true)).toThrow(/no recorded input/)
    const loaded = completeCapture(
      missing,
      { ...sample, traceOutput: '' },
      { 'input.value': 'unrelated', 'gen_ai.response.text': 'answer' },
    )
    expect(loaded.traceInput).toEqual(sample.traceInput)
    expect(loaded.traceOutput).toEqual('answer')
    const inputOnly = completeCapture(missing, null, {
      'gen_ai.input.messages': sample.traceInput,
    })
    expect(exampleFromTrace(inputOnly, true).expectedOutput).toBeUndefined()
  })
})
