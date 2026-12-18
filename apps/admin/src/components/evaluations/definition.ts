import { optionalPage } from '@/components/evaluations/route-values'
import { z } from 'zod'
import type { Evaluation, EvaluationDraft, EvalRun } from '@/server/evals'
import type { JsonObject } from '@/server/datasets'
import { versionConfig, type PromptVersion } from '@/server/prompts'
import type { PlaygroundVariant } from '@/stores/playground-store'

export const editorSearch = z.object({
  dataset: z.string().optional(),
  version: z.string().optional(),
  scorer: z.string().optional(),
  prompt: z.string().optional(),
  promptVersion: optionalPage,
  fromRun: z.string().optional(),
  task: z.string().optional(),
})

export type EditorSearch = z.infer<typeof editorSearch>

export function savedDraft(e: Evaluation): EvaluationDraft {
  const {
    id,
    revision,
    name,
    description,
    datasetId,
    datasetVersionId,
    evalTargetId,
    evalTargetType,
    evalConfig,
    scorerConfigIds,
    cronExpression,
    timezone,
    enabled,
  } = e
  return {
    id,
    revision,
    name,
    description,
    datasetId,
    datasetVersionId,
    evalTargetId,
    evalTargetType,
    evalConfig,
    scorerConfigIds,
    cronExpression,
    timezone,
    enabled,
    gates: e.gates.map(({ scorerConfigId, minimum }) => ({
      scorerConfigId,
      minimum,
    })),
  }
}

export function newDraft(search: EditorSearch, run?: EvalRun): EvaluationDraft {
  const evalConfig = { ...run?.evalConfig }
  delete evalConfig.playground
  return {
    name: run?.name ?? '',
    description: run?.description ?? '',
    datasetId: search.dataset ?? run?.datasetId ?? '',
    datasetVersionId: search.version ?? run?.datasetVersionId ?? '',
    evalTargetType: 'model',
    evalTargetId: run?.evalTargetId ?? '',
    evalConfig,
    scorerConfigIds: search.scorer
      ? [search.scorer]
      : (run?.scorerConfigIds ?? []),
    gates:
      run?.gateResults.flatMap((g) =>
        g.gate
          ? [{ scorerConfigId: g.gate.scorerConfigId, minimum: g.gate.minimum }]
          : [],
      ) ?? [],
    cronExpression: '',
    timezone: 'UTC',
    enabled: false,
  }
}

// A handoff uses the current Playground state. No prompt or response text in
// query strings, local storage or analytics events.
export function taskConfig(v: PlaygroundVariant): JsonObject {
  const cfg: JsonObject = {
    prompt_messages: v.messages
      .filter((m) => m.text.trim())
      .map((m) => ({ role: m.role, content: m.text })),
    templating: v.templating,
  }
  if (v.temperature !== undefined) cfg.temperature = v.temperature
  if (v.topP !== undefined) cfg.top_p = v.topP
  if (v.maxTokens !== undefined) cfg.max_tokens = v.maxTokens
  if (v.outputFormat === 'json_object')
    cfg.response_format = { type: 'json_object' }
  return cfg
}

export function promptConfig(
  version: PromptVersion,
  promptName: string,
  appendInput: boolean,
): JsonObject {
  const defaults = versionConfig(version)
  const messages = version.messages.map((m) => ({
    role: m.role,
    content: m.content,
  }))
  if (appendInput) messages.push({ role: 'user', content: '{{input}}' })
  const config: JsonObject = {
    prompt_id: version.promptId,
    prompt_name: promptName,
    prompt_version_id: version.id,
    prompt_version: version.version,
    prompt_messages: messages,
    templating: appendInput ? 'mustache' : (defaults.templating ?? 'mustache'),
  }
  if (defaults.temperature !== undefined)
    config.temperature = defaults.temperature
  if (defaults.topP !== undefined) config.top_p = defaults.topP
  if (defaults.maxTokens !== undefined) config.max_tokens = defaults.maxTokens
  if (defaults.outputFormat === 'json_object')
    config.response_format = { type: 'json_object' }
  return config
}

export function scheduleParts(cron: string) {
  const match = /^(\d+) (\d+) \* \* (\*|1-5)$/.exec(cron)
  return {
    mode: !cron
      ? 'off'
      : !match
        ? 'custom'
        : match[3] === '1-5'
          ? 'weekdays'
          : 'daily',
    time: match
      ? `${match[2].padStart(2, '0')}:${match[1].padStart(2, '0')}`
      : '02:00',
  }
}

export function makeCron(mode: string, time: string, custom: string) {
  if (mode === 'off') return ''
  if (mode === 'custom') return custom.trim()
  const [hour, minute] = time.split(':')
  return `${Number(minute)} ${Number(hour)} * * ${mode === 'daily' ? '*' : '1-5'}`
}
