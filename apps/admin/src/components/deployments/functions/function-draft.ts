/**
 * The create and edit form's state, and how it becomes a create or update
 * request. Kept apart from the form so the rules that protect stored data
 * are tested:
 * - a "Wrap an API" function only ever sends its name and description, so
 *   mappings set through the API are never overwritten with empty ones;
 * - header values already stored are kept unless a new value is typed, and
 *   the form never holds them in a field;
 * - the one timeout is written to both the webhook and the function, since
 *   the webhook executor prefers its own;
 * - max retries is never sent (no executor reads it), so stored values stay.
 */
import type { CreateFunctionParams, Function, JsonObject, UpdateFunctionParams } from '@/server/functions'
import {
  kindOf,
  modeOf,
  parseSchemaText,
  rowsProblem,
  rowsToSchema,
  runtimeOption,
  schemaToRows,
  type FunctionKind,
  type InputRow,
  type NetworkMode,
} from './function-model'

export type HeaderDraft = {
  key: string
  /** The value already stored. Never rendered; kept so an untouched header is sent back as it was. */
  stored?: string
  /** A new value typed in; empty keeps `stored`. */
  value: string
}

export type FunctionDraft = {
  name: string
  description: string
  kind: FunctionKind
  method: string
  url: string
  headers: HeaderDraft[]
  runtime: string
  code: string
  packages: string
  network: NetworkMode
  hosts: string
  inputs: InputRow[]
  /** Set when the inputs are edited as JSON Schema; null while they are rows. */
  schemaText: string | null
  timeoutSec: string
  memoryMb: string
}

export const DEFAULT_TIMEOUT_MS = 30_000
/** The sandbox backend's default; the old form's 128 did not match it. */
export const DEFAULT_MEMORY_MB = 512

export const CODE_STARTERS: Record<string, string> = {
  python3: 'async def handler(args: dict) -> dict:\n    return {"result": "hello"}',
  nodejs20: 'export default async function (args) {\n  return { result: "hello" }\n}',
  deno: 'export default async function (args: Record<string, unknown>) {\n  return { result: "hello" }\n}',
}

export function newDraft(kind: FunctionKind = 'url'): FunctionDraft {
  return {
    name: '',
    description: '',
    kind,
    method: 'POST',
    url: '',
    headers: [],
    runtime: 'python3',
    code: '',
    packages: '',
    network: 'deny',
    hosts: '',
    inputs: [],
    schemaText: null,
    timeoutSec: String(DEFAULT_TIMEOUT_MS / 1000),
    memoryMb: String(DEFAULT_MEMORY_MB),
  }
}

export function draftFrom(fn: Function): FunctionDraft {
  const kind = kindOf(fn.mode) ?? 'url'
  const rows = schemaToRows(fn.parameters)
  const timeoutMs = (kind === 'url' ? fn.webhook?.timeoutMs : 0) || fn.timeoutMs || DEFAULT_TIMEOUT_MS
  const network = fn.isolated?.networkMode
  return {
    ...newDraft(kind),
    name: fn.name,
    description: fn.description ?? '',
    method: fn.webhook?.method || fn.proxy?.method || 'POST',
    url: fn.webhook?.url ?? '',
    headers: Object.entries(fn.webhook?.headers ?? {}).map(([key, stored]) => ({ key, stored: String(stored), value: '' })),
    runtime: runtimeOption(fn.isolated?.runtime)?.value ?? fn.isolated?.runtime ?? 'python3',
    code: fn.isolated?.code ?? '',
    packages: (fn.isolated?.packages ?? []).join(', '),
    network: network === 'whitelist' || network === 'allow' ? network : 'deny',
    hosts: (fn.isolated?.allowedHosts ?? []).join(', '),
    inputs: rows ?? [],
    schemaText: rows ? null : JSON.stringify(fn.parameters ?? {}, null, 2),
    timeoutSec: String(Math.round(timeoutMs / 1000)),
    memoryMb: String(fn.memoryMb || DEFAULT_MEMORY_MB),
  }
}

function list(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

export function draftSchema(draft: FunctionDraft): { ok: true; schema: JsonObject } | { ok: false; error: string } {
  if (draft.schemaText !== null) return parseSchemaText(draft.schemaText)
  const problem = rowsProblem(draft.inputs)
  return problem ? { ok: false, error: problem } : { ok: true, schema: rowsToSchema(draft.inputs) }
}

function headersOf(draft: FunctionDraft): Record<string, string> {
  const out: Record<string, string> = {}
  for (const h of draft.headers) {
    const key = h.key.trim()
    const value = h.value || h.stored || ''
    if (key && value) out[key] = value
  }
  return out
}

/** What stops the draft from saving, said plainly, or null. */
export function draftProblem(draft: FunctionDraft): string | null {
  const name = draft.name.trim()
  if (!name) return 'Give the function a name.'
  if (!/^[A-Za-z_][A-Za-z0-9_-]*$/.test(name)) return 'Names use letters, numbers, underscores and hyphens, and start with a letter.'
  if (draft.kind === 'api') return null
  if (draft.kind === 'url') {
    let url: URL | null = null
    try {
      url = new URL(draft.url.trim())
    } catch {
      url = null
    }
    if (!url || (url.protocol !== 'http:' && url.protocol !== 'https:')) return 'Enter the full URL to call, starting with https://.'
    for (const h of draft.headers) {
      if (!h.key.trim() && (h.value || h.stored)) return 'Every header needs a name.'
      if (h.key.trim() && !h.value && !h.stored) return `Enter a value for the ${h.key.trim()} header.`
    }
  }
  if (draft.kind === 'code') {
    if (!draft.code.trim()) return 'Write the code to run.'
    if (draft.network === 'whitelist' && list(draft.hosts).length === 0) return 'List the hosts the code may reach.'
    const mem = Number(draft.memoryMb)
    if (!Number.isInteger(mem) || mem < 64) return 'Memory is a whole number of MB, at least 64.'
  }
  const sec = Number(draft.timeoutSec)
  if (!Number.isFinite(sec) || sec <= 0) return 'The time limit is a number of seconds above zero.'
  const schema = draftSchema(draft)
  return schema.ok ? null : schema.error
}

function timeoutMs(draft: FunctionDraft): number {
  return Math.round(Number(draft.timeoutSec) * 1000)
}

export function draftToCreate(draft: FunctionDraft): Omit<CreateFunctionParams, 'tenantId'> {
  const schema = draftSchema(draft)
  const base = {
    name: draft.name.trim(),
    description: draft.description.trim() || undefined,
    mode: modeOf(draft.kind),
    parameters: schema.ok ? schema.schema : undefined,
    timeoutMs: timeoutMs(draft),
  }
  if (draft.kind === 'code') {
    return {
      ...base,
      memoryMb: Number(draft.memoryMb),
      isolated: {
        runtime: draft.runtime,
        code: draft.code,
        packages: list(draft.packages),
        networkMode: draft.network,
        allowedHosts: draft.network === 'whitelist' ? list(draft.hosts) : [],
      },
    }
  }
  return {
    ...base,
    webhook: { url: draft.url.trim(), method: draft.method, headers: headersOf(draft), timeoutMs: timeoutMs(draft) },
  }
}

export function draftToUpdate(draft: FunctionDraft, fn: Pick<Function, 'id' | 'mode'>): Omit<UpdateFunctionParams, 'tenantId'> {
  const named = { id: fn.id, name: draft.name.trim(), description: draft.description.trim() }
  const kind = kindOf(fn.mode)
  // Proxy mappings cannot be edited here; sending a proxy block would
  // replace them with empty ones.
  if (kind !== 'url' && kind !== 'code') return named
  const schema = draftSchema(draft)
  const common = { ...named, parameters: schema.ok ? schema.schema : undefined, timeoutMs: timeoutMs(draft) }
  if (kind === 'code') {
    return {
      ...common,
      memoryMb: Number(draft.memoryMb),
      isolated: {
        runtime: draft.runtime,
        code: draft.code,
        packages: list(draft.packages),
        networkMode: draft.network,
        allowedHosts: draft.network === 'whitelist' ? list(draft.hosts) : [],
      },
    }
  }
  return {
    ...common,
    webhook: { url: draft.url.trim(), method: draft.method, headers: headersOf(draft), timeoutMs: timeoutMs(draft) },
  }
}
