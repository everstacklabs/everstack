import type {
  EvalRun,
  EvaluationDraft,
  PlaygroundMetric,
  PlaygroundSelection,
} from '@/server/evals'
import type { JsonObject } from '@/server/datasets'
import type { PromptConfigInput, PromptMessageInput } from '@/server/prompts'
import { newDraft } from '../definition'
import { runName, costText, meanText } from '../comparison'
import { countLabel } from '../outcomes'

export type Selection = PlaygroundSelection['subset']
type PromptOrigin = {
  id: string
  name: string
  version: number
  versionId?: string
}
export type Draft = {
  model: string
  messages: PromptMessageInput[]
  temperature: string
  maxTokens: string
  topP: string
  json: boolean
  engine: 'mustache' | 'jinja' | 'none'
  scorers: string[]
  version?: PromptOrigin
  origin?: PromptOrigin
  extra: JsonObject
}

export function previousSelection(run?: EvalRun) {
  const raw = run?.evalConfig?.playground
  if (
    !raw ||
    typeof raw !== 'object' ||
    Array.isArray(raw) ||
    typeof raw.run_id !== 'string' ||
    run?.trigger !== 'playground'
  )
    return
  const { run_id: runId, against_run_id, scorer_id, subset, seed } = raw
  return {
    runId,
    against: typeof against_run_id === 'string' ? against_run_id : undefined,
    scorerId: typeof scorer_id === 'string' ? scorer_id : undefined,
    subset:
      subset === 'worse'
        ? ('worse' as const)
        : subset === 'random'
          ? ('random' as const)
          : ('all' as const),
    seed: typeof seed === 'string' ? seed : '',
  }
}

function readVersion(c: JsonObject): Draft['version'] {
  if (typeof c.prompt_id !== 'string' || typeof c.prompt_version !== 'number')
    return
  return {
    id: c.prompt_id,
    version: c.prompt_version,
    name: typeof c.prompt_name === 'string' ? c.prompt_name : 'Prompt',
    versionId:
      typeof c.prompt_version_id === 'string' ? c.prompt_version_id : undefined,
  }
}

function messages(c: JsonObject): PromptMessageInput[] {
  const raw = c.prompt_messages
  const out: PromptMessageInput[] = []
  if (Array.isArray(raw)) {
    for (const m of raw) {
      if (!m || typeof m !== 'object' || Array.isArray(m)) continue
      if (
        (m.role === 'system' || m.role === 'assistant' || m.role === 'user') &&
        typeof m.content === 'string'
      )
        out.push({ role: m.role, content: m.content })
    }
  }
  if (!out.length) out.push({ role: 'user', content: '{{input}}' })
  if (!out.some((m) => m.role === 'system'))
    out.unshift({ role: 'system', content: '' })
  return out
}

export function initialDraft(run: EvalRun): Draft {
  const cfg = run.evalConfig ?? {}
  const format = cfg.response_format
  const extra = { ...cfg }
  for (const key of [
    'prompt_name',
    'prompt_id',
    'prompt_version',
    'prompt_version_id',
    'prompt_messages',
    'dataset_version_id',
    'templating',
    'temperature',
    'top_p',
    'max_tokens',
    'model',
    'messages',
    'playground',
  ])
    delete extra[key]
  const json =
    !!format &&
    typeof format === 'object' &&
    !Array.isArray(format) &&
    format.type === 'json_object'
  if (json) delete extra.response_format
  return {
    model: run.evalTargetId,
    messages: messages(cfg),
    temperature: String(cfg.temperature ?? ''),
    maxTokens: String(cfg.max_tokens ?? ''),
    topP: String(cfg.top_p ?? ''),
    engine:
      cfg.templating === 'none' || cfg.templating === 'jinja'
        ? cfg.templating
        : 'mustache',
    json,
    scorers: run.scorerConfigIds,
    version: readVersion(cfg),
    extra,
  }
}

// Keep the next save attached to the prompt a user started from. Only an
// unmodified version may be represented as that exact version in a run.
export function editDraft(draft: Draft, patch: Partial<Draft>): Draft {
  return {
    ...draft,
    ...patch,
    origin: draft.version ?? draft.origin,
    version: undefined,
  }
}

export const cleanMessages = (d: Draft) =>
  d.messages.filter((m) => m.content.trim())
export function promptSettings(d: Draft): PromptConfigInput {
  return {
    model: d.model,
    temperature: d.temperature === '' ? undefined : Number(d.temperature),
    maxTokens: d.maxTokens === '' ? undefined : Number(d.maxTokens),
    topP: d.topP === '' ? undefined : Number(d.topP),
    outputFormat: d.json ? 'json_object' : 'text',
    templating: d.engine,
  }
}

export function payload(d: Draft): JsonObject {
  const settings = promptSettings(d)
  const cfg: JsonObject = {
    ...d.extra,
    templating: d.engine,
    prompt_messages: cleanMessages(d).map((m) => ({ ...m })),
  }
  if (d.version) {
    cfg.prompt_id = d.version.id
    cfg.prompt_name = d.version.name
    cfg.prompt_version = d.version.version
    if (d.version.versionId) cfg.prompt_version_id = d.version.versionId
  }
  if (settings.temperature !== undefined) cfg.temperature = settings.temperature
  if (settings.topP !== undefined) cfg.top_p = settings.topP
  if (settings.maxTokens !== undefined) cfg.max_tokens = settings.maxTokens
  if (d.json) cfg.response_format = { type: 'json_object' }
  return cfg
}

export function experiment(source: EvalRun, draft: Draft): EvaluationDraft {
  return {
    ...newDraft({}, source),
    name: `${source.name} · Draft`,
    evalTargetId: draft.model,
    evalConfig: payload(draft),
    scorerConfigIds: draft.scorers,
    gates: source.gateResults.flatMap((r) =>
      r.gate && draft.scorers.includes(r.gate.scorerConfigId)
        ? [{ scorerConfigId: r.gate.scorerConfigId, minimum: r.gate.minimum }]
        : [],
    ),
  }
}

export function draftProblem(draft: Draft) {
  if (!draft.model.trim()) return 'Choose a model.'
  if (!cleanMessages(draft).some((m) => m.role === 'user'))
    return 'Add a user message.'
  const { temperature, topP, maxTokens } = promptSettings(draft)
  if (
    temperature !== undefined &&
    (!Number.isFinite(temperature) || temperature < 0 || temperature > 2)
  )
    return 'Temperature must be between 0 and 2.'
  if (topP !== undefined && (!Number.isFinite(topP) || topP < 0 || topP > 1))
    return 'Top P must be between 0 and 1.'
  if (
    maxTokens !== undefined &&
    (!Number.isSafeInteger(maxTokens) || maxTokens < 1)
  )
    return 'Max tokens must be a positive integer.'
}

export function changes(before: Draft, after: Draft) {
  const rows = Math.max(before.messages.length, after.messages.length)
  let count = 0
  for (let i = 0; i < rows; i++) {
    const a = before.messages[i],
      b = after.messages[i]
    if (a?.role !== b?.role || a?.content !== b?.content) count++
  }
  for (const key of [
    'model',
    'temperature',
    'maxTokens',
    'topP',
    'json',
    'engine',
  ] as const)
    if (before[key] !== after[key]) count++
  const a = new Set(before.scorers),
    b = new Set(after.scorers)
  for (const id of a) if (!b.has(id)) count++
  for (const id of b) if (!a.has(id)) count++
  return count
}

export function sourceName(run: EvalRun) {
  const v = readVersion(run.evalConfig ?? {})
  return v ? `${v.name} v${v.version}` : runName(run)
}

export function metricValue(m: PlaygroundMetric, n?: number) {
  if (n === undefined) return '–'
  if (m.kind === 'cost') {
    if (n <= 0 || n >= 1) return costText(n)
    if (n < 0.000001) return '<0.0001¢'
    return (
      (100 * n).toLocaleString('en-US', { maximumSignificantDigits: 2 }) + '¢'
    )
  }
  if (m.kind === 'words')
    return n.toLocaleString(undefined, { maximumFractionDigits: 1 })
  if (m.isBoolean) return `${Math.round(n * m.count)} of ${m.count}`
  return meanText(n)
}

export function metricDetail(m: PlaygroundMetric) {
  if (m.draft === undefined) return countLabel(m.count, 'original answer')
  if (m.original === undefined) return countLabel(m.count, 'new score')
  if (m.kind === 'score') {
    if (!m.better && !m.worse) return 'No change'
    return [
      m.better ? `${m.better} better` : '',
      m.worse ? `${m.worse} worse` : '',
    ]
      .filter(Boolean)
      .join(' · ')
  }
  const delta = m.draft - m.original
  if (!delta) return 'No change'
  if (m.kind === 'cost') {
    if (m.original <= 0) return 'No earlier price'
    const change = Math.abs((100 * delta) / m.original)
    return `${change < 0.05 ? '<0.1' : change.toFixed(1)}% ${delta > 0 ? 'more' : 'less'}`
  }
  return `${Number(Math.abs(delta).toFixed(1))} ${delta > 0 ? 'longer' : 'shorter'}`
}

export function draftSummary(m?: PlaygroundMetric) {
  if (!m?.count || m.original === undefined || m.draft === undefined) return ''
  const rows = countLabel(m.count, 'row')
  const every = m.count === 1 ? 'the only row' : `all ${rows}`
  if (m.better === m.count) return `${m.name} improved on ${every}. `
  if (m.worse === m.count) return `${m.name} fell on ${every}. `
  if (!m.better && !m.worse) return `${m.name} stayed the same on ${every}. `
  if (!m.better)
    return `${m.name} fell on ${m.worse} of ${rows} with no improvements. `
  if (!m.worse)
    return `${m.name} improved on ${m.better} of ${rows} with no declines. `
  return `${m.name} improved on ${m.better} of ${rows} and fell on ${m.worse}. `
}
