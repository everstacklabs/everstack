import { describe, expect, it } from 'vitest'
import { create } from '@everstack/client'
import {
  DatasetItemSchema,
  EvalRunItemSchema,
  EvalRunSchema,
} from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import { renderRow, structToText, hasRowInput } from '@/lib/evaluation-template'
import { parseExamples, parseExampleField, exportExamples } from './examples'
import { exportItems, replayExample, resultsCsv, scoresFor } from './results'

describe('example import and export', () => {
  it('preserves embedded commas, quotations, newlines and metadata in a CSV', () => {
    const raw =
      '\uFEFFinput,expected_output,metadata\r\n"Give ""one"",\nanswer","yes","{""locale"":""en""}"\r\n'
    expect(parseExamples(raw, 'samples.CSV')).toEqual([
      {
        input: { content: 'Give "one",\nanswer' },
        expectedOutput: { content: 'yes' },
        metadata: { locale: 'en' },
      },
    ])
    expect(() => parseExamples('input,input\nA,B', 'a.csv')).toThrow('unique')
    expect(() => parseExamples('input\n"oops', 'a.csv')).toThrow('Unclosed')
    expect(() => parseExamples('input,expected\nA,B,C', 'a.csv')).toThrow(
      'CSV row 2',
    )
  })
  it('handles JSONL, structured conversations and plain zero and false answers', () => {
    const rows = parseExamples(
      '{"input":[{"role":"user","content":"Hi"}],"expected":false}\n\n{"input":"Next","expected_output":0}',
      'c.jsonl',
    )
    expect(rows[0].input).toEqual({
      messages: [{ role: 'user', content: 'Hi' }],
    })
    expect(rows.map((r) => r.expectedOutput)).toEqual([
      { content: 'false' },
      { content: '0' },
    ])
    expect(() => parseExamples('{"input":"A"}\n{', 'a.ndjson')).toThrow(
      'line 2',
    )
    expect(() => parseExampleField('[]', 'Input', true)).toThrow('object')
    expect(parseExampleField('hello', 'Input', false)).toEqual({
      content: 'hello',
    })
  })
  it('exports a frozen version in pages without dropping trace lineage or accepting duplicate rows', async () => {
    const item = (id: string) =>
      create(DatasetItemSchema, {
        id,
        input: { content: id },
        sourceTraceId: 'trace',
        sourceObservationId: 'span',
      })
    const examples = await exportExamples('ds', 'v1', async (q) => {
      expect(q).toMatchObject({
        datasetId: 'ds',
        datasetVersionId: 'v1',
        status: 'active',
      })
      return { items: [item(String(q.offset))], total: 2 }
    })
    expect(parseExamples(JSON.stringify(examples), 'reimport.json')).toEqual(
      examples,
    )
    await expect(
      exportExamples('ds', '', async () => ({
        items: [item('repeat')],
        total: 2,
      })),
    ).rejects.toThrow('changed')
  })
  it('protects spreadsheet cells and stops when a response page is missing', async () => {
    const row = create(EvalRunItemSchema, {
      id: 'id',
      status: 'failed',
      error: ' =SUM("oops")',
      scores: { Correct: false, Correct_reason: 'no', Help: 0 },
    })
    expect(scoresFor(row)).toMatchObject([
      { label: 'No', detail: 'no', low: true },
      { label: '0', low: true },
    ])
    const all = await exportItems('run', async () => ({
      items: [row],
      total: 1,
    }))
    expect(resultsCsv(all)).toContain(`"' =SUM(""oops"")"`)
    await expect(
      exportItems('run', async () => ({ items: [], total: 1 })),
    ).rejects.toThrow('all examples')
    await expect(
      exportItems('run', async () => ({ items: [row], total: 0 })),
    ).rejects.toThrow('changed')
  })
})

describe('template and replay parity', () => {
  const inputFields = {
    content: 'Hello {{expected}}',
    context: 'Support',
    ticket: { id: 0, resolved: false },
  }
  const row = {
    input: structToText(inputFields),
    inputFields,
    expected: 'Expected',
  }
  const text =
    '{{input}} {{ context }} #{{input.ticket.id}} {{input.ticket.resolved}} {{expected}}'
  it('uses the same values as the runner without recursive substitution or expression evaluation', () => {
    expect(renderRow(text, row, 'mustache')).toBe(
      'Hello {{expected}} Support #0 false Expected',
    )
    expect(renderRow(text, row, 'none')).toBe(text)
    expect(renderRow('{{input.constructor}}-{{unknown}}', row, 'jinja')).toBe(
      '-{{unknown}}',
    )
    expect(hasRowInput('{{ input.city }}')).toBe(true)
    expect(structToText({ z: 1, b: 2 })).toBe('{"b":2,"z":1}')
    expect(structToText({ prompt: 'a', city: 'b' })).toBe('a')
  })
  it('replays the exact row with captured settings and interpolation disabled after rendering', () => {
    const run = create(EvalRunSchema, {
      evalTargetId: 'm',
      evalConfig: {
        temperature: 0,
        max_tokens: 42,
        top_p: 0.2,
        templating: 'mustache',
        prompt_messages: [{ role: 'user', content: text }],
      },
    })
    const item = create(EvalRunItemSchema, {
      input: inputFields,
      expectedOutput: { content: 'Expected' },
    })
    expect(replayExample(run, item)).toMatchObject({
      model: 'm',
      temperature: 0,
      settings: { maxTokens: 42, topP: 0.2, templating: 'none' },
      messages: [
        { role: 'user', text: 'Hello {{expected}} Support #0 false Expected' },
      ],
    })
  })
})
