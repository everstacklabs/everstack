import { describe, expect, it, vi } from 'vitest'
import { create } from '@everstack/client'
import { EvalRunSchema } from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import { PromptVersionSchema } from '@everstack/proto/everstack/prompts/v1/prompts_pb'
import {
  editorSearch,
  makeCron,
  promptConfig,
  scheduleParts,
} from '../definition'
import { optionalFlag, optionalPage } from '../route-values'
import {
  changes,
  draftProblem,
  editDraft,
  experiment,
  initialDraft,
  payload,
  previousSelection,
} from './draft'
vi.mock('@/server', () => ({ createServerTransport: () => ({}) }))

describe('draft handoffs', () => {
  const v = create(PromptVersionSchema, {
    id: 'v7',
    promptId: 'p',
    version: 7,
    messages: [{ role: 'user', content: '{{input.city}}' }],
    config: { temperature: 0, max_tokens: 60, topP: 0.4 },
  })
  const config = promptConfig(v, 'Support', false)
  const run = create(EvalRunSchema, {
    id: '31',
    name: 'Check',
    trigger: 'playground',
    datasetId: 'ds',
    datasetVersionId: 'pinned',
    evalTargetId: 'm',
    scorerConfigIds: ['A', 'B'],
    gateResults: [
      { gate: { scorerConfigId: 'A', minimum: 0.6 } },
      { gate: { scorerConfigId: 'B', minimum: 0 } },
    ],
    evalConfig: {
      ...config,
      playground: {
        run_id: '27',
        against_run_id: '25',
        subset: 'worse',
        scorer_id: 'A',
      },
      retrieval: { enabled: true },
    },
  })
  it('reopens the selected rows, preserving zero defaults and prompt identity', () => {
    const draft = initialDraft(run)
    expect(draftProblem(draft)).toBeUndefined()
    expect(previousSelection(run)).toMatchObject({
      runId: '27',
      against: '25',
      subset: 'worse',
      scorerId: 'A',
    })
    expect(previousSelection({ ...run, trigger: 'manual' })).toBeUndefined()
    expect(payload(draft)).toEqual({ ...config, retrieval: { enabled: true } })
    expect(config).toMatchObject({
      temperature: 0,
      max_tokens: 60,
      top_p: 0.4,
      prompt_version: 7,
      prompt_version_id: 'v7',
    })
  })
  it('retains lineage on edit without attributing unsaved content to the published version', () => {
    const draft = initialDraft(run)
    const edit = editDraft(draft, { model: 'm2' })
    const changed = editDraft(edit, { temperature: '0.8' })
    expect(changed.origin).toEqual(draft.version)
    expect(payload(changed)).not.toHaveProperty('prompt_id')
    expect(changes(draft, changed)).toBe(2)
    expect(draftProblem({ ...changed, temperature: '4' })).toContain(
      'Temperature',
    )
    expect(draftProblem({ ...changed, maxTokens: '0' })).toContain('positive')
  })
  it('promotes a draft to a whole dataset evaluation with only retained gates and no selection metadata', () => {
    const draft = { ...initialDraft(run), scorers: ['B'] }
    const e = experiment(run, draft)
    expect(e).toMatchObject({
      datasetId: 'ds',
      datasetVersionId: 'pinned',
      evalTargetId: 'm',
      enabled: false,
      gates: [{ scorerConfigId: 'B', minimum: 0 }],
    })
    expect(e.evalConfig).not.toHaveProperty('playground')
  })
  it('round trips schedules, optional flags and numeric URL values', () => {
    expect(optionalFlag.parse('false')).toBe(false)
    expect(optionalFlag.parse('true')).toBe(true)
    expect(optionalPage.parse('2.2')).toBeUndefined()
    expect(editorSearch.parse({ promptVersion: '7' })).toEqual({
      promptVersion: 7,
    })
    expect(makeCron('weekdays', '03:06', '')).toBe('6 3 * * 1-5')
    expect(scheduleParts('6 3 * * 1-5')).toEqual({
      mode: 'weekdays',
      time: '03:06',
    })
    expect(scheduleParts('0,15 3 * * *').mode).toBe('custom')
    expect(makeCron('off', '04:01', '')).toBe('')
  })
})
