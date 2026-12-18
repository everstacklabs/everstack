import { contentText, renderRow, structToText } from '@/lib/evaluation-template'
import type {
  EvalRun,
  EvalRunItem,
  GetEvalRunItemsParams,
} from '@/server/evals'
import type { PlaygroundRole } from '@/stores/playground-store'
import { scoreText } from './outcomes'

export function readable(value: unknown): string {
  if (value == null) return ''
  if (Array.isArray(value)) return value.map(readable).join('\n')
  if (typeof value !== 'object') return String(value)
  const v = value as Record<string, unknown>
  if (Array.isArray(v.choices)) return readable(v.choices)
  if (
    v.message &&
    typeof v.message === 'object' &&
    ('index' in v || 'finish_reason' in v)
  )
    return readable(v.message)
  if (Array.isArray(v.messages))
    return v.messages
      .map((m) => (m?.role ? `${m.role} · ${readable(m)}` : readable(m)))
      .join('\n')
  if (Array.isArray(v.tool_calls) && v.tool_calls.length)
    return [readable(v.content), readable(v.tool_calls)]
      .filter(Boolean)
      .join('\n')
  if (v.content !== undefined && (v.role || Object.keys(v).length === 1))
    return contentText(v.content) ?? readable(v.content)
  if ('text' in v && (v.type === 'text' || Object.keys(v).length === 1))
    return readable(v.text)
  if (Object.keys(v).length === 1) {
    for (const key of [
      'input',
      'output',
      'value',
      'answer',
      'expected',
      'expected_output',
      'raw',
    ])
      if (key in v) return readable(v[key])
  }
  return Object.keys(v).length ? JSON.stringify(v, null, 2) : ''
}

// A row can include retrieved passages and template variables alongside the
// question. Only split the display. Replays, exports and editors use the source.
export function inputParts(value: unknown) {
  const whole = () => ({
    preview: readable(value),
    fields: [] as [string, unknown][],
  })
  if (!value || typeof value !== 'object' || Array.isArray(value))
    return whole()
  const row = value as Record<string, unknown>
  if (row.role || Array.isArray(row.tool_calls)) return whole()
  const primary = Array.isArray(row.messages)
    ? 'messages'
    : [
        'question',
        'query',
        'content',
        'prompt',
        'input',
        'text',
        'request',
        'instruction',
      ].find((k) => Object.hasOwn(row, k) && row[k] != null && row[k] !== '')
  if (!primary) return whole()
  const preview =
    primary === 'messages'
      ? readable({ messages: row.messages })
      : readable(row[primary])
  if (!preview.trim()) return whole()
  return { preview, fields: Object.entries(row).filter(([k]) => k !== primary) }
}

export const inputPreview = (value: unknown) => inputParts(value).preview

export function scoresFor(item: EvalRunItem) {
  const scores = item.scores ?? {}
  const names = new Set(
    Object.keys(scores).map((k) => k.replace(/_(error|reason)$/, '')),
  )
  return Array.from(names).map((name) => {
    const value = scores[name]
    const error = scores[name + '_error']
    return {
      name,
      label: error
        ? 'Error'
        : value === true
          ? 'Yes'
          : value === false
            ? 'No'
            : typeof value === 'number'
              ? scoreText(value)
              : readable(value) || 'Missing',
      low: !!error || value === false || value === 0,
      detail: readable(error ?? scores[name + '_reason']),
    }
  })
}

export function replayExample(run: EvalRun, item: EvalRunItem) {
  const cfg = run.evalConfig ?? {}
  const source = item.input ?? {}
  const input = readable(
    source.content ??
      source.prompt ??
      source.input ??
      source.text ??
      source.raw ??
      source,
  )
  const row = {
    input: structToText(item.input),
    inputFields: item.input,
    expected: structToText(item.expectedOutput),
  }
  const template = cfg.prompt_messages
  const messages = Array.isArray(template)
    ? template
    : (source.messages ?? (source.message ? [source.message] : source.input))
  const rendered = Array.isArray(messages)
    ? messages.flatMap((m) => {
        if (!m || typeof m !== 'object' || Array.isArray(m)) return []
        const role: PlaygroundRole =
          m.role === 'system' || m.role === 'assistant' ? m.role : 'user'
        const content = readable(m.content)
        return [
          {
            role,
            text: Array.isArray(template)
              ? renderRow(content, row, String(cfg.templating))
              : content,
          },
        ]
      })
    : []
  return {
    model: run.evalTargetId,
    temperature:
      typeof cfg.temperature === 'number' ? cfg.temperature : undefined,
    settings: {
      maxTokens:
        typeof cfg.max_tokens === 'number' ? cfg.max_tokens : undefined,
      topP: typeof cfg.top_p === 'number' ? cfg.top_p : undefined,
      outputFormat:
        cfg.response_format &&
        typeof cfg.response_format === 'object' &&
        !Array.isArray(cfg.response_format) &&
        cfg.response_format.type === 'json_object'
          ? ('json_object' as const)
          : ('text' as const),
      templating: 'none' as const,
    },
    messages: rendered.length
      ? rendered
      : [{ role: 'user' as const, text: input }],
  }
}

// An export always covers the complete run. A partial file on a failed page
// can easily be mistaken for the result of the entire test.
export async function exportItems(
  runId: string,
  load: (
    params: GetEvalRunItemsParams,
  ) => Promise<{ items: EvalRunItem[]; total: number }>,
) {
  const all: EvalRunItem[] = []
  let total: number | undefined
  do {
    const page = await load({ runId, limit: 250, offset: all.length })
    if (total !== undefined && page.total !== total)
      throw new Error('Run changed during export. Try again.')
    total = page.total
    if (!page.items.length && all.length < total)
      throw new Error('Could not read all examples. Try again.')
    all.push(...page.items)
  } while (all.length < total)
  if (
    all.length !== total ||
    new Set(all.map((row) => row.id)).size !== all.length
  )
    throw new Error('Run changed during export. Try again.')
  return all.map((row) => ({
    id: row.id,
    input: row.input,
    expectedOutput: row.expectedOutput,
    output: row.output,
    status: row.status,
    error: row.error,
    scores: row.scores,
    latencyMs: String(row.latencyMs),
    tokenUsage: row.tokenUsage,
    traceId: row.traceId,
  }))
}

function csvField(value: unknown) {
  const raw = typeof value === 'string' ? value : JSON.stringify(value ?? null)
  const safe = /^[\s]*[=+\-@]/.test(raw) ? `'${raw}` : raw
  return `"${safe.replaceAll('"', '""')}"`
}

export function resultsCsv(rows: Awaited<ReturnType<typeof exportItems>>) {
  if (!rows.length) return ''
  return [
    Object.keys(rows[0]).join(','),
    ...rows.map((row) => Object.values(row).map(csvField).join(',')),
  ].join('\r\n')
}
