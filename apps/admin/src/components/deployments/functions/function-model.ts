/**
 * What the Functions page knows, as plain functions: how a function is
 * named to people, the inputs it takes, the state of its recent runs, what
 * a failure most likely means, which agents can call it, and how giving it
 * to (or taking it from) an agent changes that agent's tool list.
 *
 * Nothing here calls the backend; the page and its tests share it.
 */
import { ExecutionMode, type Function, type FunctionRun, type JsonObject, type JsonValue } from '@/server/functions'

// ─── Kinds ──────────────────────────────────────────────────────────

export type FunctionKind = 'url' | 'api' | 'code'

/** People-facing names for the backend's webhook, proxy and isolated modes. */
export const KIND_LABEL: Record<FunctionKind, string> = {
  url: 'Call a URL',
  api: 'Wrap an API',
  code: 'Run code',
}

export function kindOf(mode: ExecutionMode): FunctionKind | null {
  if (mode === ExecutionMode.WEBHOOK) return 'url'
  if (mode === ExecutionMode.PROXY) return 'api'
  if (mode === ExecutionMode.ISOLATED) return 'code'
  return null
}

export function modeOf(kind: FunctionKind): ExecutionMode {
  return kind === 'url' ? ExecutionMode.WEBHOOK : kind === 'api' ? ExecutionMode.PROXY : ExecutionMode.ISOLATED
}

/** The runtimes the sandbox maps (executor/isolated.go mapRuntime), canonical value first. */
export const RUNTIMES = [
  { value: 'python3', label: 'Python', aliases: ['python3', 'python'], language: 'python', file: 'function.py' },
  { value: 'nodejs20', label: 'Node', aliases: ['nodejs20', 'node20', 'node'], language: 'javascript', file: 'function.mjs' },
  { value: 'deno', label: 'Deno', aliases: ['deno'], language: 'typescript', file: 'function.ts' },
] as const

export function runtimeOption(runtime: string | undefined) {
  return RUNTIMES.find((r) => (r.aliases as readonly string[]).includes(runtime ?? ''))
}

export const NETWORK_MODES = [
  { value: 'deny', label: 'No internet' },
  { value: 'whitelist', label: 'Only some hosts' },
  { value: 'allow', label: 'Open internet' },
] as const

export type NetworkMode = (typeof NETWORK_MODES)[number]['value']

// ─── Inputs (the function's JSON Schema) ────────────────────────────

export const INPUT_TYPES = ['string', 'number', 'integer', 'boolean'] as const
export type InputType = (typeof INPUT_TYPES)[number]

export type InputRow = { name: string; type: InputType; required: boolean; description: string }

type Schema = { type?: unknown; properties?: Record<string, unknown>; required?: unknown }

function asSchema(parameters: JsonObject | undefined): Schema {
  return (parameters ?? {}) as Schema
}

function propertyEntries(parameters: JsonObject | undefined): [string, Record<string, unknown>][] {
  const props = asSchema(parameters).properties
  if (!props || typeof props !== 'object' || Array.isArray(props)) return []
  return Object.entries(props).map(([k, v]) => [k, v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {}])
}

function requiredSet(parameters: JsonObject | undefined): Set<string> {
  const req = asSchema(parameters).required
  return new Set(Array.isArray(req) ? req.filter((r): r is string => typeof r === 'string') : [])
}

/**
 * Properties with the required ones first. The schema travels as a protobuf
 * Struct, which does not keep key order, so this is the stable order shown.
 */
function orderedEntries(parameters: JsonObject | undefined): [string, Record<string, unknown>][] {
  const required = requiredSet(parameters)
  const entries = propertyEntries(parameters)
  return [...entries.filter(([n]) => required.has(n)), ...entries.filter(([n]) => !required.has(n))]
}

/** The inputs in signature order: `lookup_customer(email, include_orders?)`. */
export function signatureParams(parameters: JsonObject | undefined): { name: string; optional: boolean }[] {
  const required = requiredSet(parameters)
  return orderedEntries(parameters).map(([name]) => ({ name, optional: !required.has(name) }))
}

/**
 * The schema as editable rows, or null when it holds more than rows can say
 * (nested objects, enums, defaults, other top-level keys), so the editor
 * opens it as JSON instead of silently dropping what rows cannot hold.
 */
export function schemaToRows(parameters: JsonObject | undefined): InputRow[] | null {
  const schema = asSchema(parameters)
  const topKeys = Object.keys(schema)
  if (topKeys.some((k) => !['type', 'properties', 'required'].includes(k))) return null
  if (schema.type !== undefined && schema.type !== 'object') return null
  const required = requiredSet(parameters)
  const rows: InputRow[] = []
  for (const [name, prop] of orderedEntries(parameters)) {
    if (Object.keys(prop).some((k) => k !== 'type' && k !== 'description')) return null
    if (!INPUT_TYPES.includes(prop.type as InputType)) return null
    if (prop.description !== undefined && typeof prop.description !== 'string') return null
    rows.push({ name, type: prop.type as InputType, required: required.has(name), description: (prop.description as string) ?? '' })
  }
  return rows
}

/** Rows back to a JSON Schema object. Blank names are skipped. */
export function rowsToSchema(rows: InputRow[]): JsonObject {
  const properties: JsonObject = {}
  const required: string[] = []
  for (const row of rows) {
    const name = row.name.trim()
    if (!name) continue
    const prop: JsonObject = { type: row.type }
    if (row.description.trim()) prop.description = row.description.trim()
    properties[name] = prop
    if (row.required) required.push(name)
  }
  return required.length ? { type: 'object', properties, required } : { type: 'object', properties }
}

/** A problem with the rows that would make a bad schema, or null. */
export function rowsProblem(rows: InputRow[]): string | null {
  const seen = new Set<string>()
  for (const row of rows) {
    const name = row.name.trim()
    if (!name) continue
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(name)) return `"${name}" is not a valid input name. Use letters, numbers and underscores.`
    if (seen.has(name)) return `There are two inputs called "${name}".`
    seen.add(name)
  }
  return null
}

/** Parses "Edit as JSON Schema" text: an object schema, or the reason it is not one. */
export function parseSchemaText(text: string): { ok: true; schema: JsonObject } | { ok: false; error: string } {
  if (!text.trim()) return { ok: true, schema: { type: 'object', properties: {} } }
  let value: unknown
  try {
    value = JSON.parse(text)
  } catch {
    return { ok: false, error: 'This is not valid JSON.' }
  }
  if (!value || typeof value !== 'object' || Array.isArray(value)) return { ok: false, error: 'The schema must be a JSON object.' }
  const schema = value as Schema
  if (schema.type !== undefined && schema.type !== 'object') return { ok: false, error: 'The schema\'s type must be "object".' }
  if (schema.properties !== undefined && (typeof schema.properties !== 'object' || Array.isArray(schema.properties) || schema.properties === null)) {
    return { ok: false, error: '"properties" must be an object.' }
  }
  if (schema.required !== undefined && (!Array.isArray(schema.required) || schema.required.some((r) => typeof r !== 'string'))) {
    return { ok: false, error: '"required" must be a list of input names.' }
  }
  return { ok: true, schema: value as JsonObject }
}

// ─── Try it ─────────────────────────────────────────────────────────

export type FieldType = InputType | 'json'
export type TryField = { name: string; type: FieldType; required: boolean; description: string }

/** One Try it field per input; anything rows cannot type is entered as JSON. */
export function tryFields(parameters: JsonObject | undefined): TryField[] {
  const required = requiredSet(parameters)
  return orderedEntries(parameters).map(([name, prop]) => ({
    name,
    type: INPUT_TYPES.includes(prop.type as InputType) ? (prop.type as InputType) : 'json',
    required: required.has(name),
    description: typeof prop.description === 'string' ? prop.description : '',
  }))
}

/** Form values: text for everything, "true"/"false" for switches. */
export type TryValues = Record<string, string>

export function emptyValues(fields: TryField[]): TryValues {
  return Object.fromEntries(fields.map((f) => [f.name, f.type === 'boolean' ? 'false' : '']))
}

/**
 * The input to send, or what is wrong with the form. Blank optional fields
 * are left out; switches are always sent.
 */
export function buildInput(fields: TryField[], values: TryValues): { ok: true; input: JsonObject } | { ok: false; error: string } {
  const input: JsonObject = {}
  for (const field of fields) {
    const raw = values[field.name] ?? ''
    if (field.type === 'boolean') {
      input[field.name] = raw === 'true'
      continue
    }
    if (!raw.trim()) {
      if (field.required) return { ok: false, error: `${field.name} is required.` }
      continue
    }
    if (field.type === 'string') {
      input[field.name] = raw
    } else if (field.type === 'number' || field.type === 'integer') {
      const n = Number(raw)
      if (!Number.isFinite(n)) return { ok: false, error: `${field.name} must be a number.` }
      if (field.type === 'integer' && !Number.isInteger(n)) return { ok: false, error: `${field.name} must be a whole number.` }
      input[field.name] = n
    } else {
      try {
        input[field.name] = JSON.parse(raw) as JsonValue
      } catch {
        return { ok: false, error: `${field.name} must be valid JSON.` }
      }
    }
  }
  return { ok: true, input }
}

export type StoredInputReview =
  | { status: 'ok'; values: TryValues }
  | { status: 'incomplete' }
  | { status: 'invalid'; reason: string }

function matchesType(type: FieldType, value: unknown): boolean {
  switch (type) {
    case 'string':
      return typeof value === 'string'
    case 'number':
      return typeof value === 'number' && Number.isFinite(value)
    case 'integer':
      return typeof value === 'number' && Number.isInteger(value)
    case 'boolean':
      return typeof value === 'boolean'
    default:
      return true
  }
}

/**
 * Checks a run's stored input before it fills the Try it form. The recorder
 * keeps only the first 2,000 bytes with no marker, so text that does not
 * parse was cut short: that is "incomplete", and the form stays blank. Input
 * that parses but does not fit the function's inputs today is "invalid".
 * Only a complete, valid input is offered back, and it is never sent until
 * someone presses Run.
 */
export function reviewStoredInput(preview: string, parameters: JsonObject | undefined): StoredInputReview {
  let value: unknown
  try {
    value = JSON.parse(preview)
  } catch {
    return { status: 'incomplete' }
  }
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return { status: 'invalid', reason: 'The saved input is not a set of named inputs.' }
  }
  const fields = tryFields(parameters)
  const byName = new Map(fields.map((f) => [f.name, f]))
  const record = value as Record<string, unknown>
  for (const key of Object.keys(record)) {
    if (!byName.has(key)) return { status: 'invalid', reason: `The saved input has "${key}", which this function no longer takes.` }
  }
  const values = emptyValues(fields)
  for (const field of fields) {
    const v = record[field.name]
    if (v === undefined || v === null) {
      if (field.required) return { status: 'invalid', reason: `The saved input has no ${field.name}, which is required.` }
      continue
    }
    if (!matchesType(field.type, v)) {
      return { status: 'invalid', reason: `The saved ${field.name} is not ${field.type === 'integer' ? 'a whole number' : `a ${field.type}`}.` }
    }
    values[field.name] = field.type === 'json' ? JSON.stringify(v) : String(v)
  }
  return { status: 'ok', values }
}

// ─── Runs ───────────────────────────────────────────────────────────

export type Tick = 'none' | 'ok' | 'bad'

/** `count` ticks, oldest left, newest right; missing runs are blank. Runs arrive newest first. */
export function runTicks(runs: FunctionRun[] | undefined, count: number): Tick[] {
  const recent = (runs ?? []).slice(0, count).reverse()
  const ticks: Tick[] = recent.map((r) => (r.success ? 'ok' : 'bad'))
  return [...Array<Tick>(count - ticks.length).fill('none'), ...ticks]
}

export type RunState = {
  /** No history read yet. */
  loading: boolean
  runs: FunctionRun[]
  /** The newest run failed and the function is on. */
  failing: boolean
  /** Consecutive failures counted back from the newest run. */
  failStreak: number
  /** Every run in the window failed, so the streak may be longer. */
  streakFillsWindow: boolean
  /** When the current run of failures began (as far as the window shows). */
  failingSinceMs?: number
  lastRun?: FunctionRun
  lastFailed?: FunctionRun
  lastWorked?: FunctionRun
}

export function runState(runs: FunctionRun[] | undefined, enabled: boolean, windowSize: number): RunState {
  const list = runs ?? []
  let streak = 0
  while (streak < list.length && !list[streak].success) streak++
  const failing = enabled && streak > 0
  return {
    loading: runs === undefined,
    runs: list,
    failing,
    failStreak: streak,
    streakFillsWindow: streak > 0 && streak === list.length && list.length >= windowSize,
    failingSinceMs: streak > 0 ? list[streak - 1].startedAtMs : undefined,
    lastRun: list[0],
    lastFailed: list.find((r) => !r.success),
    lastWorked: list.find((r) => r.success),
  }
}

/** Failing functions first; otherwise the server's order (newest first) is kept. */
export function sortFailingFirst<T>(items: T[], isFailing: (item: T) => boolean): T[] {
  return items
    .map((item, index) => ({ item, index, failing: isFailing(item) }))
    .sort((a, b) => Number(b.failing) - Number(a.failing) || a.index - b.index)
    .map((x) => x.item)
}

/** "2 agents", "support-triage and sales-outreach", "a, b and c". */
export function joinNames(names: string[]): string {
  if (names.length <= 1) return names[0] ?? ''
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/**
 * The one line above the list, shown only when something is failing. The
 * first part is set in bold by the page.
 */
export function failingSummary(
  failing: { name: string; streak: number; fillsWindow: boolean; agents: string[] }[],
): { lead: string; rest: string } | null {
  if (failing.length === 0) return null
  if (failing.length > 1) {
    return { lead: `${failing.length} functions are failing.`, rest: ` ${joinNames(failing.map((f) => f.name))} each returned an error on their last run.` }
  }
  const [f] = failing
  const runs = f.fillsWindow
    ? ` All of its last ${f.streak} runs returned an error.`
    : f.streak === 1
      ? ' Its last run returned an error.'
      : ` Its last ${f.streak} runs returned an error.`
  const who =
    f.agents.length === 0
      ? ' No agent can call it yet.'
      : f.agents.length === 1
        ? ` ${f.agents[0]} is the only agent that can call it.`
        : ` ${joinNames(f.agents)} can call it.`
  return { lead: `${f.name} is failing.`, rest: runs + who }
}

/**
 * A plain reading of a failed run: which side most likely broke. A rule on
 * the error type and message, no model call; null when the rule has nothing
 * better to say than the error itself.
 */
export function errorMeaning(run: Pick<FunctionRun, 'errorType' | 'errorMessage'>): string | null {
  const message = run.errorMessage ?? ''
  const status = /returned status (\d{3})/.exec(message)
  if (run.errorType === 'timeout' || /deadline exceeded|timed? ?out/i.test(message)) {
    return 'The call ran past its time limit. The other service is slow or not answering; check it, or give the function more time.'
  }
  if (status && status[1].startsWith('5')) {
    return `The latest call returned HTTP ${status[1]}. The other service failed to answer, so check it and anything in front of it before retrying.`
  }
  if (status && (status[1] === '401' || status[1] === '403')) {
    return `The other service refused the request with HTTP ${status[1]}. Check the credentials the function sends.`
  }
  if (status && status[1].startsWith('4')) {
    return `The other service rejected the request with HTTP ${status[1]}. Check the URL and what the function sends.`
  }
  if (/no such host|connection refused|dial tcp|network is unreachable/i.test(message)) {
    return 'The function could not reach the other service. Check the URL, and that the host is up and reachable from the gateway.'
  }
  if (/invalid|validation/i.test(run.errorType)) {
    return 'The inputs did not match what the function takes. Check what the caller passed.'
  }
  return null
}

/** Who made a run, in words. Console runs are recorded as "api", so they read the same. */
export function runSource(source: string): string {
  if (source === 'agent' || source === 'tool') return 'An agent'
  if (source === 'workflow') return 'A workflow'
  if (source === 'api') return 'API or console'
  return source || 'Unknown'
}

/** Lowercases a label's first word for use mid-sentence, keeping acronyms such as "API". */
export function midSentence(label: string): string {
  return /^[A-Z][a-z]/.test(label) ? label[0].toLowerCase() + label.slice(1) : label
}

/** "14:39" today, "5 Dec 14:39" before. */
export function runTime(ms: number, now = new Date()): string {
  if (!ms) return 'unknown'
  const date = new Date(ms)
  const clock = date.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false })
  if (date.toDateString() === now.toDateString()) return clock
  return `${date.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })} ${clock}`
}

/** "2 min ago", "3 h ago", "4 d ago". */
export function ago(ms: number, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - ms) / 1000))
  if (s < 60) return 'just now'
  if (s < 3600) return `${Math.floor(s / 60)} min ago`
  if (s < 86_400) return `${Math.floor(s / 3600)} h ago`
  return `${Math.floor(s / 86_400)} d ago`
}

// ─── Agents ─────────────────────────────────────────────────────────

type ToolHolder = { tools: string[] }

/** Agents hold a function by name (the invoker looks it up by name); an id is honoured too. */
export function refersTo(tool: string, fn: Pick<Function, 'id' | 'name'>): boolean {
  return tool === fn.name || tool === fn.id
}

export function agentsThatCall<A extends ToolHolder>(agents: A[], fn: Pick<Function, 'id' | 'name'>): A[] {
  return agents.filter((a) => (a.tools ?? []).some((t) => refersTo(t, fn)))
}

/**
 * The agent's full tool list with this function added by name. Every other
 * tool (built-ins, MCP tools, other functions) is kept in order; the write
 * replaces the whole list, so it must start from the agent's current list.
 */
export function withFunction(tools: string[], fn: Pick<Function, 'id' | 'name'>): string[] {
  if (tools.some((t) => refersTo(t, fn))) return [...tools]
  return [...tools, fn.name]
}

/** The agent's full tool list without this function (by name or id); everything else kept. */
export function withoutFunction(tools: string[], fn: Pick<Function, 'id' | 'name'>): string[] {
  return tools.filter((t) => !refersTo(t, fn))
}

/** After a rename: the old name swapped for the new one in place, nothing else touched. */
export function renamedFunction(tools: string[], oldName: string, newName: string): string[] {
  const out: string[] = []
  for (const t of tools) {
    const next = t === oldName ? newName : t
    if (!out.includes(next)) out.push(next)
  }
  return out
}

// ─── Secrets ────────────────────────────────────────────────────────

/**
 * A header value as the page shows it: dots, and the last four characters
 * only when the value is long enough that four do not give it away.
 */
export function maskSecret(value: string): string {
  const dots = '••••••••'
  if (value.length < 16) return dots
  return `${dots}${value.slice(-4)}`
}

/** "Authorization: Bearer ••••••••4f2a": a scheme word is kept, the secret is masked. */
export function maskHeader(value: string): string {
  const scheme = /^(Bearer|Basic|Token|Bot)\s+(.+)$/i.exec(value)
  return scheme ? `${scheme[1]} ${maskSecret(scheme[2])}` : maskSecret(value)
}
