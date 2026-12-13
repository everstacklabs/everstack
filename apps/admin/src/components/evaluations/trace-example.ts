import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import type { JsonObject, JsonValue } from '@/server/datasets'
import type { Example } from './examples'
import { inputPreview, readable } from './results'

type Capture = Pick<
  Trace,
  | 'traceId'
  | 'traceInput'
  | 'traceOutput'
  | 'requestedModel'
  | 'llmModel'
  | 'servedModel'
  | 'provider'
  | 'totalCost'
>
const object = (v?: JsonValue): v is JsonObject =>
  !!v && typeof v === 'object' && !Array.isArray(v)

function decode(text: string): JsonValue | undefined {
  if (!text.trim()) return
  try {
    return JSON.parse(text)
  } catch {
    return text
  }
}

export function traceInput(text: string): JsonObject | undefined {
  const v = decode(text)
  if (v === undefined || v === null || v === '') return
  if (Array.isArray(v)) {
    if (!v.length) return
    return v.every((m) => object(m) && typeof m.role === 'string')
      ? { messages: v }
      : { content: v }
  }
  if (object(v)) return Object.keys(v).length ? v : undefined
  return { content: String(v) }
}

export function question(text: string) {
  const input = traceInput(text)
  // A conversation's system instruction is rarely the question being tested.
  // The preview may shorten the question. The import keeps every turn.
  if (Array.isArray(input?.messages)) {
    const user = input.messages
      .slice()
      .reverse()
      .find((m) => object(m) && m.role === 'user')
    if (object(user)) return readable(user)
  }
  return inputPreview(input)
}

// Gateway captures may contain the response envelope, its choices or a single
// assistant message. Use the same first completion as the evaluation runner.
export function traceReference(text: string): JsonObject | undefined {
  let value = decode(text)
  if (object(value) && Array.isArray(value.choices)) value = value.choices
  if (Array.isArray(value)) {
    if (!value.length) return
    const first = value[0]
    if (object(first) && object(first.message)) value = first.message
    else if (
      object(first) &&
      typeof first.text === 'string' &&
      'index' in first
    )
      value = first.text
    else if (value.every((m) => object(m) && typeof m.role === 'string')) {
      value = value
        .slice()
        .reverse()
        .find((m) => object(m) && m.role === 'assistant')
    } else return { content: value }
  }
  if (
    object(value) &&
    object(value.message) &&
    ('index' in value || 'finish_reason' in value)
  )
    value = value.message
  if (object(value)) return Object.keys(value).length ? value : undefined
  if (value !== undefined && value !== null && value !== '')
    return { content: String(value) }
}

// Fall back to attributes when the trace list or a legacy trace summary has
// no body. Never mix in the messages of an arbitrary child span.
export function completeCapture(
  trace: Capture,
  full?: Capture | null,
  attrs: Record<string, string> = {},
): Capture {
  return {
    ...trace,
    traceInput:
      trace.traceInput ||
      full?.traceInput ||
      attrs['trace.input'] ||
      attrs['llm.request.messages'] ||
      attrs['gen_ai.request.messages'] ||
      attrs['gen_ai.input.messages'] ||
      attrs['input.value'] ||
      '',
    traceOutput:
      trace.traceOutput ||
      full?.traceOutput ||
      attrs['trace.output'] ||
      attrs['llm.response.choices'] ||
      attrs['gen_ai.response.messages'] ||
      attrs['gen_ai.output.messages'] ||
      attrs['gen_ai.response.text'] ||
      attrs['output.value'] ||
      '',
    llmModel:
      trace.llmModel ||
      full?.llmModel ||
      full?.servedModel ||
      attrs['llm.request.model'] ||
      attrs['model.requested'] ||
      '',
    requestedModel: trace.requestedModel || full?.requestedModel || '',
    provider: trace.provider || full?.provider || '',
  }
}

export function exampleFromTrace(
  trace: Capture,
  includeAnswer: boolean,
): Example {
  const input = traceInput(trace.traceInput)
  if (!input)
    throw new Error(
      'A selected trace has no recorded input. Deselect it before importing.',
    )
  return {
    input,
    expectedOutput: includeAnswer
      ? traceReference(trace.traceOutput)
      : undefined,
    sourceTraceId: trace.traceId,
    metadata: {
      model: trace.llmModel || trace.servedModel || trace.requestedModel,
      provider: trace.provider,
      totalCost: String(trace.totalCost),
    },
  }
}
