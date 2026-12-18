import type {
  CreateDatasetItemBatchParams,
  DatasetItem,
  JsonObject,
  ListDatasetItemsParams,
} from '@/server/datasets'
import type { PlaygroundRole } from '@/stores/playground-store'
import { readable } from './results'

export type Example = CreateDatasetItemBatchParams['items'][number]

export function asObject(value: unknown, field: string): JsonObject {
  if (!value || typeof value !== 'object' || Array.isArray(value))
    throw new Error(`${field} must be a JSON object.`)
  return value as JsonObject
}

// Plain strings and primitive answers have a single canonical wire shape.
// Use the same shape as the runner's output and the prompt editor.
function asContent(value: unknown, input: boolean): JsonObject | undefined {
  if (value === undefined || value === null || value === '') return undefined
  if (Array.isArray(value))
    return input ? { messages: value } : { content: value }
  if (typeof value === 'object') return value as JsonObject
  return { content: String(value) }
}

export function parseExampleField(
  text: string,
  field: string,
  structured: boolean,
): JsonObject {
  if (!text.trim()) return {}
  if (!structured) return { content: text }
  try {
    return asObject(JSON.parse(text), field)
  } catch (e) {
    if (e instanceof SyntaxError)
      throw new Error(`Enter valid JSON for ${field}.`)
    throw e
  }
}

function example(row: unknown, index: number): Example {
  const data = asObject(row, `Row ${index + 1}`)
  const input = asContent(data.input, true)
  if (!input || !Object.keys(input).length)
    throw new Error(`Row ${index + 1} needs a nonempty input.`)
  const expectedOutput = asContent(
    data.expected_output ?? data.expectedOutput ?? data.expected,
    false,
  )
  const metadata =
    data.metadata == null || data.metadata === ''
      ? undefined
      : asObject(data.metadata, `Metadata in row ${index + 1}`)
  const trace = data.source_trace_id ?? data.sourceTraceId
  const observation = data.source_observation_id ?? data.sourceObservationId
  return {
    input,
    expectedOutput,
    metadata,
    sourceTraceId: typeof trace === 'string' ? trace : undefined,
    sourceObservationId:
      typeof observation === 'string' ? observation : undefined,
  }
}

// Quoted commas, escaped quotes and embedded line breaks are valid CSV.
// Refuse malformed records as a group instead of silently losing examples.
function csvRecords(text: string) {
  const records: string[][] = []
  let row: string[] = [],
    cell = '',
    quoted = false,
    closed = false
  for (let i = 0; i < text.length; i++) {
    const ch = text[i]
    if (quoted) {
      if (ch !== '"') cell += ch
      else if (text[i + 1] === '"') {
        cell += '"'
        i++
      } else {
        quoted = false
        closed = true
      }
    } else if (ch === ',' || ch === '\n' || ch === '\r') {
      row.push(cell)
      cell = ''
      closed = false
      if (ch !== ',') {
        if (row.length > 1 || row[0].trim()) records.push(row)
        row = []
        if (ch === '\r' && text[i + 1] === '\n') i++
      }
    } else if (closed) {
      if (!/\s/.test(ch))
        throw new Error(
          `Unexpected text after a quoted field in CSV row ${records.length + 1}.`,
        )
    } else if (ch === '"' && !cell) {
      quoted = true
    } else cell += ch
  }
  if (quoted)
    throw new Error(`Unclosed quote in CSV row ${records.length + 1}.`)
  if (row.length || cell.trim() || closed) records.push([...row, cell])
  return records
}

export function parseExamples(raw: string, filename: string): Example[] {
  const text = raw.replace(/^\uFEFF/, '')
  let rows: unknown[]
  if (/\.csv$/i.test(filename)) {
    const [header, ...entries] = csvRecords(text)
    const fields =
      header?.map((h) =>
        h
          .trim()
          .toLowerCase()
          .replace(/^expectedoutput$/, 'expected_output'),
      ) ?? []
    if (!fields.includes('input'))
      throw new Error('CSV files need an input column.')
    if (new Set(fields).size !== fields.length)
      throw new Error('Use a unique header for each CSV column.')
    rows = entries.map((entry, index) => {
      if (entry.length !== fields.length)
        throw new Error(
          `CSV row ${index + 2} has ${entry.length} fields. Expected ${fields.length}.`,
        )
      return Object.fromEntries(
        fields.map((field, i) => {
          const cell = entry[i]
          if (/^\s*[\[{]/.test(cell)) {
            try {
              return [field, JSON.parse(cell)]
            } catch {
              /* a plain text prompt can start with a bracket */
            }
          }
          return [field, cell]
        }),
      )
    })
  } else if (/\.jsonl$|\.ndjson$/i.test(filename)) {
    rows = text.split(/\r?\n/).flatMap((line, index) => {
      if (!line.trim()) return []
      try {
        return [JSON.parse(line)]
      } catch {
        throw new Error(`Invalid JSON on line ${index + 1}.`)
      }
    })
  } else {
    let decoded: unknown
    try {
      decoded = JSON.parse(text)
    } catch {
      throw new Error('Choose a valid JSON, JSONL or CSV file.')
    }
    if (Array.isArray(decoded)) rows = decoded
    else {
      const record = asObject(decoded, 'File')
      const contents = record.items ?? record.data
      rows =
        !('input' in record) && Array.isArray(contents) ? contents : [record]
    }
  }
  if (!rows.length) throw new Error('No examples found in this file.')
  return rows.map(example)
}

export async function exportExamples(
  datasetId: string,
  datasetVersionId: string,
  load: (
    params: ListDatasetItemsParams,
  ) => Promise<{ items: DatasetItem[]; total: number }>,
) {
  const items: Example[] = []
  const seen = new Set<string>()
  let total: number | undefined
  do {
    const page = await load({
      datasetId,
      datasetVersionId,
      status: 'active',
      limit: 200,
      offset: items.length,
    })
    if (total !== undefined && page.total !== total)
      throw new Error('Dataset changed during export. Try again.')
    total = page.total
    if (!page.items.length && items.length < total)
      throw new Error('A page of examples is missing. Try again.')
    for (const {
      id,
      input,
      expectedOutput,
      metadata,
      sourceObservationId,
      sourceTraceId,
    } of page.items) {
      if (seen.has(id) || !input)
        throw new Error('Dataset changed during export. Try again.')
      seen.add(id)
      items.push({
        input,
        expectedOutput,
        metadata,
        sourceTraceId,
        sourceObservationId,
      })
    }
  } while (items.length < total)
  if (items.length !== total)
    throw new Error('Dataset changed during export. Try again.')
  return items
}

export function exampleConversation(item: DatasetItem) {
  const messages = item.input?.messages
  const turns = Array.isArray(messages)
    ? messages.flatMap((m) => {
        if (!m || typeof m !== 'object' || Array.isArray(m)) return []
        const role: PlaygroundRole =
          m.role === 'system' || m.role === 'assistant' ? m.role : 'user'
        return [{ role, text: readable(m.content) }]
      })
    : []
  return {
    messages: turns.length
      ? turns
      : [{ role: 'user' as const, text: readable(item.input) }],
  }
}
