import type { Attempt, CodingTask, ProjectDraft, Runner, SourceFile, TaskSummary } from '@/server/sandbox-projects'

const encoder = new TextEncoder()
export const maxFiles = 24
export const maxBytes = 48 * 1024
export const sourceBytes = (files: SourceFile[]) => files.reduce((n, file) => n + encoder.encode(file.content).length, 0)
const filePattern = /^[A-Za-z0-9_][A-Za-z0-9_.-]*(\/[A-Za-z0-9_][A-Za-z0-9_.-]*)*\.(?:py|js|cjs|mjs|txt|json|csv|md)$/

export const isActive = (t?: TaskSummary) => t?.status === 'running' || t?.status === 'cancelling'
export const language = (path: string) => path.endsWith('.py') ? 'python' : path.endsWith('.json') ? 'json'
  : /\.(?:c|m)?js$/.test(path) ? 'javascript' : undefined

export function starter(runner: Runner): ProjectDraft {
  const node = runner === 'node'
  return {
    name: '', runner, testPath: node ? 'test.cjs' : 'test.py',
    files: node ? [
      { path: 'math.cjs', content: 'function add(a, b) {\n  return a - b\n}\n\nmodule.exports = { add }\n' },
      { path: 'test.cjs', content: "const { add } = require('./math.cjs')\nconst assert = require('node:assert/strict')\n\nassert.equal(add(2, 3), 5)\nassert.equal(add(-4, 1), -3)\nconsole.log('Both tests passed')\n" },
    ] : [
      { path: 'numbers_demo.py', content: 'def add(a, b):\n    return a - b\n' },
      { path: 'test.py', content: "from numbers_demo import add\n\nassert add(2, 3) == 5\nassert add(-4, 1) == -3\nprint('Both tests passed')\n" },
    ],
  }
}

export function draftIssue(draft: ProjectDraft) {
  if (!draft.name.trim() || encoder.encode(draft.name.trim()).length > 80) return 'Give the project a name of up to 80 bytes.'
  if (draft.files.length < 2 || draft.files.length > maxFiles) return 'Include a source file and a test entry, up to 24 files.'
  let bytes = 0
  const paths = new Set<string>()
  for (const file of draft.files) {
    if (file.path.length > 160 || !filePattern.test(file.path)) return 'Use relative paths to Python, JavaScript, JSON, text, CSV or Markdown files.'
    if (paths.has(file.path)) return 'Give each file a unique path.'
    paths.add(file.path)
    const size = encoder.encode(file.content).length
    if (size > 24576 || file.content.split('\n').length > 1501) return 'Keep each file under 24 KiB and 1,500 lines.'
    bytes += size
  }
  if (bytes > maxBytes) return 'Keep the project within 48 KiB.'
  if (!draft.files.find((f) => f.path === draft.testPath)?.content.trim()
    || language(draft.testPath) !== (draft.runner === 'node' ? 'javascript' : 'python')) {
    return 'Choose a nonempty test entry that matches the runtime.'
  }
}

export async function readFiles(input: File[]): Promise<SourceFile[]> {
  if (input.length > maxFiles || input.reduce((n, f) => n + f.size, 0) > maxBytes || input.some((f) => !filePattern.test(f.name) || f.size > 24576)) {
    throw new Error('Choose up to 24 supported text files, 24 KiB each and 48 KiB in total.')
  }
  return Promise.all(input.map(async (file) => {
    const content = new TextDecoder('utf-8', { fatal: true }).decode(await file.arrayBuffer())
    if (content.includes('\0')) throw new Error('Choose UTF-8 text files.')
    return { path: file.name, content }
  }))
}

function validAmount(value?: number): value is number {
  return value != null && Number.isFinite(value) && value >= 0
}

export function amount(value?: number) {
  if (!validAmount(value)) return 'Unavailable'
  if (value > 0 && value < 0.00000001) return '<$0.00000001'
  return `$${value.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 8 })}`
}

// A missing cost is never a free attempt. Preserve both parts and their units
// in the export so a reader can distinguish an estimate from a ledger entry.
export function totals(attempts: Attempt[], testOnly = false) {
  let compute: number | undefined = attempts.length ? 0 : undefined
  let model: number | undefined = testOnly || attempts.length ? 0 : undefined
  for (const a of attempts) {
    if (a.computeStatus !== 'not_started') {
      if (a.computeStatus !== 'settled' || !validAmount(a.settledComputeUsd)) compute = undefined
      else if (compute != null) compute += a.settledComputeUsd
    }
    if (testOnly) continue
    if (!validAmount(a.modelEstimateUsd)) model = undefined
    else if (model != null) model += a.modelEstimateUsd
  }
  return { settledComputeUsd: compute, modelEstimateUsd: model,
    estimatedTotalUsd: compute != null && model != null ? compute + model : undefined }
}

export function receipt(t: CodingTask) {
  const { projectId, taskId, model, baseVersion, createdAt, finishedAt, status, acceptedVersion, proposedDigest } = t
  return JSON.stringify({
    projectId, taskId, model, baseVersion, createdAt, finishedAt, status, acceptedVersion, proposedDigest,
    testOnly: !!t.testOnly,
    currency: 'USD',
    computeBasis: 'gross_before_allowances',
    modelBasis: t.testOnly ? 'not_used' : 'estimate',
    ...totals(t.attempts, t.testOnly),
    attempts: t.attempts.map(({ output: _output, ...rest }) => rest),
  }, null, 2)
}

export function projectError(error: unknown) {
  if (error instanceof Error) {
    const body = error.message.match(/^RPC error \d+: (.*)$/)?.[1]
    if (body) {
      try {
        const { code, message } = JSON.parse(body)
        if (code === 'permission_denied') return 'You need project access to do this. Running or steering also requires inference access.'
        if (code === 'aborted' || code === 'already_exists') return 'The project or task changed. Refresh before continuing.'
        if (code === 'resource_exhausted') return 'Check active tasks and project limits, then try again.'
        if (code === 'invalid_argument' && typeof message === 'string' && message.startsWith('invalid project request: ')) {
          return message.slice('invalid project request: '.length)
        }
      } catch { /* Keep transport details out of the page. */ }
    }
  }
  return 'Could not confirm the change. Check the task history or retry with the same inputs.'
}
