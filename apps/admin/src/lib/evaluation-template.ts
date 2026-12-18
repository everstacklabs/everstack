/**
 * The same variable subset as eval_runner.renderPromptTemplate. Do not
 * evaluate expressions or recursively expand braces in a row value.
 */
const rowVariable =
  /\{\{\s*(input|expected|context|input\.[a-zA-Z0-9_.-]+)\s*\}\}/g
export const usesRowInput = (name: string) =>
  name === 'input' ||
  name === 'context' ||
  /^input\.[a-zA-Z0-9_.-]+$/.test(name)
export const hasRowInput = (text: string) =>
  Array.from(text.matchAll(rowVariable)).some((m) => usesRowInput(m[1]))
const isObject = (v: unknown): v is Record<string, unknown> =>
  !!v && typeof v === 'object' && !Array.isArray(v)

// Match the gateway's stable object key order when an entire object is sent.
function jsonText(value: unknown): string {
  if (Array.isArray(value)) return '[' + value.map(jsonText).join(',') + ']'
  if (isObject(value))
    return (
      '{' +
      Object.keys(value)
        .sort()
        .map((k) => jsonText(k) + ':' + jsonText(value[k]))
        .join(',') +
      '}'
    )
  return (JSON.stringify(value) ?? 'null').replace(
    /[<>&\u2028\u2029]/g,
    (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'),
  )
}

// Gateway trace captures store text as an ordered list of content blocks.
// Preserve the full JSON when any block carries non-text evidence.
export function contentText(value: unknown): string | undefined {
  if (typeof value === 'string') return value
  if (!Array.isArray(value) || !value.length) return
  let text = ''
  for (const part of value) {
    if (!isObject(part) || typeof part.text !== 'string') return
    if (
      part.type !== undefined &&
      !['text', 'input_text', 'output_text'].includes(String(part.type))
    )
      return
    text += part.text
  }
  return text
}

export function structToText(value: unknown): string {
  if (value == null) return ''
  if (isObject(value)) {
    for (const key of [
      'input',
      'value',
      'text',
      'output',
      'expected',
      'expected_output',
      'content',
      'prompt',
    ]) {
      if (!Object.hasOwn(value, key)) continue
      if (key === 'content')
        return contentText(value[key]) ?? structToText(value[key])
      return structToText(value[key])
    }
    const keys = Object.keys(value)
    if (keys.length === 1) return structToText(value[keys[0]])
  }
  return typeof value === 'object' ? jsonText(value) : String(value)
}

type Row = {
  input: string
  expected?: string
  inputFields?: Record<string, unknown>
}

export function rowVariableValue(row: Row, name: string): string {
  if (name === 'expected') return row.expected ?? ''
  if (name === 'input') return row.input
  if (!usesRowInput(name)) return ''
  let fields: unknown = row.inputFields
  // A manually edited row or chat sample may be supplied as JSON.
  if (!fields && row.input.trimStart().startsWith('{')) {
    try {
      fields = JSON.parse(row.input)
    } catch {
      return ''
    }
  }
  for (const key of name.replace(/^input\./, '').split('.')) {
    if (!isObject(fields) || !Object.hasOwn(fields, key)) return ''
    fields = fields[key]
  }
  return structToText(fields)
}

export function renderRow(text: string, row: Row, engine: string): string {
  return engine === 'none'
    ? text
    : text.replace(rowVariable, (_, name: string) =>
        rowVariableValue(row, name),
      )
}
