import { afterEach, describe, expect, it, vi } from 'vitest'
import { projects, type Attempt, type CodingTask } from '@/server/sandbox-projects'
import { amount, draftIssue, language, projectError, receipt, starter, totals } from './project-utils'

const base: Attempt = {
  number: 1, inputTokens: 13, outcome: 'failed', output: 'private trace', modelEstimateUsd: 0.001,
  computeStatus: 'settled', settledComputeUsd: 0.000037, computeSeconds: 2,
}
const first: CodingTask = {
  taskId: 'task1', projectId: 'project', baseVersion: 1, status: 'running', model: 'm',
  prompt: 'private prompt', createdAt: new Date().toISOString(), maxAttempts: 2,
  cursor: 1, events: [{ sequence: 1, kind: 'started', message: 'private instruction', at: '' }],
  attempts: [base], diff: 'private file',
}
afterEach(() => vi.unstubAllGlobals())

describe('Sandbox projects', () => {
  it('starts with a matching test and editable source for both runtimes', () => {
    for (const runner of ['python', 'node'] as const) {
      const draft = { ...starter(runner), name: 'Addition' }
      expect(draftIssue(draft)).toBeUndefined()
      expect(language(draft.testPath)).toBe(runner === 'node' ? 'javascript' : 'python')
      expect(draftIssue({ ...draft, testPath: 'absent.py' })).toBeTruthy()
      expect(draftIssue({ ...draft, files: [...draft.files, draft.files[0]] })).toBeTruthy()
      expect(draftIssue({ ...draft, files: [...draft.files, { path: '../elsewhere.py', content: '' }] })).toBeTruthy()
      expect(draftIssue({ ...draft, files: [...draft.files, { path: 'wide.py', content: 'é'.repeat(12289) }] })).toBeTruthy()
    }
  })

  it('includes failed attempts and does not convert missing charges to zero', () => {
    const attempts = [base, { ...base, number: 2, outcome: 'passed', modelEstimateUsd: 0, settledComputeUsd: 0 }]
    expect(totals(attempts)).toMatchObject({ settledComputeUsd: 0.000037, modelEstimateUsd: 0.001 })
    expect(amount(totals(attempts).estimatedTotalUsd)).toBe('$0.001037')
    expect(totals([base, { ...base, modelEstimateUsd: undefined }]).estimatedTotalUsd).toBeUndefined()
    expect(totals([{ ...base, computeStatus: 'pending' }]).settledComputeUsd).toBeUndefined()
    expect(totals([{ ...base, computeStatus: 'cleanup_pending' }]).estimatedTotalUsd).toBeUndefined()
    expect(receipt(first)).not.toContain('private')
  })

  it('marks gross runtime value separately from any wallet charge', () => {
    expect(JSON.parse(receipt(first))).toMatchObject({
      currency: 'USD', computeBasis: 'gross_before_allowances', modelBasis: 'estimate',
      settledComputeUsd: 0.000037, estimatedTotalUsd: 0.001037,
    })
    expect(JSON.parse(receipt({ ...first, testOnly: true }))).toMatchObject({ modelBasis: 'not_used' })
  })

  it('withholds a total until there is a measured attempt and trustworthy amounts', () => {
    expect(totals([]).settledComputeUsd).toBeUndefined()
    expect(totals([], true).estimatedTotalUsd).toBeUndefined()
    expect(totals([{ ...base, modelEstimateUsd: -0.00001 }]).estimatedTotalUsd).toBeUndefined()
    expect(totals([{ ...base, settledComputeUsd: Number.NaN }]).estimatedTotalUsd).toBeUndefined()
    expect(totals([{ ...base, modelEstimateUsd: 0, settledComputeUsd: 0 }]).estimatedTotalUsd).toBe(0)
  })

  it('runs a pinned test without a model, prompt or retry and reports only settled usage', async () => {
    const attempt = { ...base, modelEstimateUsd: undefined }
    const task = { ...first, testOnly: true, model: undefined, attempts: [attempt] }
    const fetch = vi.fn().mockResolvedValue(Response.json(task))
    vi.stubGlobal('fetch', fetch)
    const run = await projects.test('project', 1, 'request')
    expect(run.testOnly).toBe(true)
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ projectId: 'project', baseVersion: 1, requestId: 'request', testOnly: true })
    expect(JSON.parse(receipt(run))).toMatchObject({ testOnly: true, modelEstimateUsd: 0, estimatedTotalUsd: 0.000037 })
    expect(receipt(run)).not.toContain('private')
    expect(totals([{ ...attempt, computeStatus: 'pending' }], true).estimatedTotalUsd).toBeUndefined()
    expect(totals([{ ...attempt, settledComputeUsd: undefined }], true).estimatedTotalUsd).toBeUndefined()
  })

  it('resumes from the recorded sequence and rejects gaps', async () => {
    const next = { sequence: 2, at: '', kind: 'editing', message: 'Editing' }
    const fetch = vi.fn().mockResolvedValueOnce(Response.json({ ...first, cursor: 2, events: [next] }))
      .mockResolvedValueOnce(Response.json({ ...first, cursor: 2, events: [{ ...next, sequence: 3 }] }))
      .mockResolvedValueOnce(Response.json({ ...first, taskId: 'task2' }))
    vi.stubGlobal('fetch', fetch)
    const updated = await projects.getTask('project', 'task1', first)
    expect(updated.events).toEqual([...first.events, next])
    expect(JSON.parse(fetch.mock.calls[0][1].body).afterSequence).toEqual(1)
    await expect(projects.getTask('project', 'task1', first)).rejects.toThrow(/history/)
    await projects.getTask('project', 'task2', first)
    expect(JSON.parse(fetch.mock.calls[2][1].body)).not.toHaveProperty('afterSequence')
  })

  it('binds an acceptance to the reviewed digest and forwards no source or credential', async () => {
    const fetch = vi.fn().mockResolvedValueOnce(Response.json(first))
    vi.stubGlobal('fetch', fetch)
    await projects.control('project', 'task1', { action: 'accept', proposedDigest: 'reviewed' }, 'stable-id')
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({
      projectId: 'project', taskId: 'task1', action: 'accept', proposedDigest: 'reviewed', requestId: 'stable-id',
    })
    expect(projectError(new Error('RPC error 500: {"message":"private payload"}'))).not.toContain('private')
  })
})
