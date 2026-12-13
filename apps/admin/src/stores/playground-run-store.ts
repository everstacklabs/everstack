import {
  renderRow,
  usesRowInput,
  rowVariableValue,
} from '@/lib/evaluation-template'
import { create } from 'zustand'
import { useSearch } from '@tanstack/react-router'
import { useMemo } from 'react'
import {
  deltaText,
  streamChatCompletion,
  type PlaygroundMessage,
} from '@/server/playground'
import { streamWorkflowExecution } from '@/server/workflow-execution'
import { getActiveOrgId } from '@/lib/active-org'
import {
  usePlaygroundStore,
  type PlaygroundVariant,
  type GridRow,
} from '@/stores/playground-store'
import { scoreOutput, type ScoreMap } from '@/server/scoring'

export type CellStatus =
  | 'idle'
  | 'queued'
  | 'running'
  | 'scoring'
  | 'done'
  | 'error'
  | 'aborted'

export type CellState = {
  status: CellStatus
  text: string
  error?: string
  traceId?: string
  correlationId?: string
  tokens?: number
  finishReason?: string
  scoringError?: string
  request?: {
    variant: PlaygroundVariant
    messages: PlaygroundMessage[]
    row: GridRow
    scorerConfigIds: string[]
  }
  ttftMs?: number
  durationMs?: number
  /** Scores from the synchronous ScoreOutput RPC, once the cell finishes. */
  scores?: ScoreMap
}

/** Stable key for a grid cell (one generation per row × variant). */
export const cellKey = (rowId: string, variantId: string) =>
  `${rowId}:${variantId}`

/** Max concurrent generations when running the whole grid. */
const GRID_CONCURRENCY = 6

// AbortControllers are intentionally kept outside the reactive store: they are
// imperative handles, not render state. Keyed by variantId (single-run) or by
// cellKey (grid runs).
const controllers = new Map<string, AbortController>()

// Signals the whole grid run to stop. Aborting in-flight cell streams is not
// enough — the worker pool must also stop pulling queued jobs, so workers check
// this before taking the next job.
let gridAbort: AbortController | null = null

function hasExplicitMessages(variant: PlaygroundVariant): boolean {
  return variant.messages.some((m) => m.text.trim())
}

/** A task's messages for a given row (non-empty, with variables substituted). */
export function rowMessages(
  row: GridRow,
  variant: PlaygroundVariant,
): PlaygroundMessage[] {
  const rendered = variant.messages
    .map((m) => ({
      role: m.role,
      text: renderRow(m.text, row, variant.templating),
    }))
    .filter((m) => m.text.trim())
  if (rendered.length > 0) return rendered
  if (variant.type === 'workflow' && row.input.trim())
    return [{ role: 'user', text: row.input }]
  return []
}

export function taskVariables(variant: PlaygroundVariant) {
  const variables = new Set<string>()
  if (variant.templating !== 'none') {
    for (const message of variant.messages) {
      for (const match of message.text.matchAll(/\{\{\s*([\w.-]+)\s*\}\}/g))
        variables.add(match[1])
    }
  }
  if (variant.type === 'workflow' && !hasExplicitMessages(variant))
    variables.add('input')
  return variables
}

// A plain prompt becomes the instruction for each case. Templates with
// explicit row variables and workflow inputs already describe their own mapping.
export function datasetTask(task: PlaygroundVariant): PlaygroundVariant {
  if (task.type !== 'prompt' && task.type !== 'workflow') return task
  if (Array.from(taskVariables(task)).some(usesRowInput)) return task
  // Literal prompts can use the same dataset template unless the text
  // itself contains braces, in which case append the row without rendering.
  if (
    task.templating === 'none' &&
    task.messages.some((m) => m.text.includes('{{'))
  )
    return task
  const messages = [...task.messages]
  const last = messages.at(-1)
  if (last?.role === 'user') {
    messages[messages.length - 1] = {
      ...last,
      text: [last.text.trimEnd(), '{{input}}'].filter(Boolean).join('\n\n'),
    }
  } else {
    messages.push({ id: 'row-input', role: 'user', text: '{{input}}' })
  }
  return { ...task, templating: 'mustache', messages }
}

/** response_format for a task, or undefined for free text. */
function responseFormatFor(
  variant: PlaygroundVariant,
): Record<string, unknown> | undefined {
  return variant.outputFormat === 'json_object'
    ? { type: 'json_object' }
    : undefined
}

export function taskReadinessError(
  variant: PlaygroundVariant,
  row?: GridRow,
): string | null {
  if (variant.type === 'prompt') {
    if (!variant.model.trim()) return 'Pick a model'
    if (!hasExplicitMessages(variant)) return 'Add a prompt message'
  } else if (variant.type === 'workflow') {
    if (!variant.workflow?.id) return 'Pick a workflow'
  } else {
    return 'This task type is unavailable'
  }
  for (const name of taskVariables(variant)) {
    if (!usesRowInput(name) && name !== 'expected')
      return 'Unsupported variable {{' + name + '}}'
    if (row && !rowVariableValue(row, name).trim())
      return 'Enter a value for {{' + name + '}}'
  }
  return null
}

export function isTaskRunnable(variant: PlaygroundVariant): boolean {
  return taskReadinessError(datasetTask(variant)) === null
}

function abortError(): Error {
  const err = new Error('The operation was aborted.')
  err.name = 'AbortError'
  return err
}

export async function executePlaygroundTask({
  variant,
  messages,
  metadata,
  signal,
  onChunk,
  onDetails,
}: {
  variant: PlaygroundVariant
  messages: PlaygroundMessage[]
  metadata: Record<string, string>
  signal: AbortSignal
  onChunk: (piece: string) => void
  onDetails: (patch: Partial<CellState>) => void
}): Promise<void> {
  if (signal.aborted) throw abortError()

  if (variant.type === 'prompt') {
    for await (const chunk of streamChatCompletion(
      {
        model: variant.model,
        messages,
        temperature: variant.temperature,
        maxTokens: variant.maxTokens,
        topP: variant.topP,
        responseFormat: responseFormatFor(variant),
        metadata,
      },
      {
        signal,
        onCorrelationId: (correlationId) => onDetails({ correlationId }),
      },
    )) {
      const piece = deltaText(chunk)
      if (signal.aborted) throw abortError()
      if (chunk.usage?.totalTokens)
        onDetails({ tokens: chunk.usage.totalTokens })
      const finishReason = chunk.choices[0]?.finishReason
      if (finishReason) onDetails({ finishReason })
      if (piece) onChunk(piece)
    }
    return
  }

  if (variant.type === 'workflow') {
    const workflowId = variant.workflow?.id
    if (!workflowId) throw new Error('Pick a workflow first')

    const tenantId = getActiveOrgId()
    if (!tenantId) throw new Error('Organization is still loading')

    let emittedText = false
    for await (const event of streamWorkflowExecution(
      {
        workflowId,
        tenantId,
        messages: messages.map((m) => ({ role: m.role, content: m.text })),
        metadata,
      },
      { signal },
    )) {
      if (signal.aborted) throw abortError()
      if (event.type === 'chunk' && event.chunkContent) {
        emittedText = true
        onChunk(event.chunkContent)
      }
      if (
        event.type === 'done' &&
        !emittedText &&
        event.data?.response_content
      ) {
        emittedText = true
        onChunk(event.data.response_content)
      }
      if (event.type === 'error' && event.error) {
        throw new Error(event.error)
      }
    }
    return
  }

  throw new Error(taskReadinessError(variant) ?? 'Unsupported task type')
}

type Metadata = Record<string, string>
type Results = Record<string, CellState>
type Scope = 'runs' | 'cells'
interface PlaygroundRunStore {
  runs: Results
  cells: Results
  runSample: (
    variants: PlaygroundVariant[],
    metadata: Metadata,
    input?: GridRow,
    scorers?: string[],
  ) => Promise<void>
  runCell: (
    row: GridRow,
    variant: PlaygroundVariant,
    metadata: Metadata,
  ) => Promise<void>
  runGrid: (metadata: Metadata) => Promise<void>
  stop: (key: string) => void
  stopAll: () => void
  stopGrid: () => void
  clear: () => void
  clearGrid: () => void
  reconcile: () => void
}

export const isRunning = (cell?: CellState) =>
  cell?.status === 'queued' ||
  cell?.status === 'running' ||
  cell?.status === 'scoring'

export const usePlaygroundRunStore = create<PlaygroundRunStore>((set, get) => {
  async function run(
    scope: Scope,
    row: GridRow,
    variant: PlaygroundVariant,
    metadata: Metadata,
    scorerConfigIds = usePlaygroundStore.getState().scorerConfigIds,
  ) {
    const key = scope === 'runs' ? variant.id : cellKey(row.id, variant.id)
    controllers.get(key)?.abort()
    const ctrl = new AbortController()
    controllers.set(key, ctrl)
    const { signal } = ctrl
    const startedAt = performance.now()
    const target = scope === 'cells' ? datasetTask(variant) : variant
    const messages = rowMessages(row, target)
    const appendLiteral =
      scope === 'cells' &&
      target.templating === 'none' &&
      hasExplicitMessages(target)
    if (appendLiteral && row.input.trim())
      messages.push({ role: 'user', text: row.input })
    const request = { variant, messages, row, scorerConfigIds }
    const elapsed = () => Math.round(performance.now() - startedAt)
    // A cleared or superseded request no longer owns the result, even if
    // its transport delivers another chunk or finishes scoring late.
    const write = (next: CellState) => {
      if (controllers.get(key) !== ctrl) return
      set((s) => ({ [scope]: { ...s[scope], [key]: next } }))
    }
    const update = (patch: Partial<CellState>) =>
      write({ ...get()[scope][key], ...patch })
    write({ status: 'running', text: '', request })
    let text = ''
    let ttftMs: number | undefined
    try {
      const error = taskReadinessError(target, row)
      if (error) throw new Error(error)
      if (appendLiteral && !row.input.trim())
        throw new Error('Enter a test input')
      await executePlaygroundTask({
        variant,
        messages,
        metadata,
        signal,
        onDetails: update,
        onChunk(piece) {
          ttftMs ??= elapsed()
          text += piece
          update({ text, ttftMs })
        },
      })
      if (signal.aborted) throw abortError()
      const durationMs = elapsed()
      if (!text)
        throw new Error(
          'The task returned no text. Check the model and prompt.',
        )
      if (scorerConfigIds.length) {
        update({ status: 'scoring', durationMs })
        try {
          const scores = await scoreOutput({
            input:
              taskVariables(variant).has('input') || scope === 'cells'
                ? row.input
                : [...messages].reverse().find((m) => m.role === 'user')?.text,
            output: text,
            expectedOutput: row.expected || undefined,
            scorerConfigIds,
            signal,
          })
          update({ scores })
        } catch (error) {
          if (!signal.aborted)
            update({
              scoringError: (error as Error).message || 'Scoring failed',
            })
        }
      }
      update({ status: signal.aborted ? 'aborted' : 'done', durationMs })
    } catch (error) {
      const aborted = signal.aborted || (error as Error).name === 'AbortError'
      update({
        status: aborted ? 'aborted' : 'error',
        error: aborted ? undefined : (error as Error).message,
        durationMs: elapsed(),
      })
    } finally {
      if (controllers.get(key) === ctrl) controllers.delete(key)
    }
  }

  function cancel(scope: Scope, only?: string) {
    const results = { ...get()[scope] }
    for (const [key, cell] of Object.entries(results)) {
      if ((only && only !== key) || !isRunning(cell)) continue
      controllers.get(key)?.abort()
      controllers.delete(key)
      results[key] = { ...cell, status: 'aborted' }
    }
    set({ [scope]: results })
  }

  return {
    runs: {},
    cells: {},
    async runSample(
      variants,
      metadata,
      sample = usePlaygroundStore.getState().sample,
      scorers,
    ) {
      await Promise.all(
        variants.map((v) => run('runs', sample, v, metadata, scorers)),
      )
    },
    runCell: (row, variant, metadata) => run('cells', row, variant, metadata),
    runGrid: async (metadata) => {
      if (Object.values(get().cells).some(isRunning)) return
      const { rows, variants, scorerConfigIds } = usePlaygroundStore.getState()
      const runnableVariants = variants.filter(isTaskRunnable)
      if (!rows.length || !runnableVariants.length) return

      // Build the (row × variant) work list and mark every cell queued so the
      // grid reads as "pending" immediately.
      const jobs: Array<{ row: GridRow; variant: PlaygroundVariant }> = []
      const queued: Record<string, CellState> = {}
      for (const row of rows) {
        for (const variant of runnableVariants) {
          jobs.push({ row, variant })
          queued[cellKey(row.id, variant.id)] = {
            status: 'queued',
            text: '',
            request: { variant, row, scorerConfigIds, messages: [] },
          }
        }
      }
      set((s) => ({ cells: { ...s.cells, ...queued } }))

      gridAbort = new AbortController()
      const signal = gridAbort.signal

      // Bounded-concurrency worker pool: a naive fan-out would open one
      // stream per cell (rows × variants), so cap in-flight work. Workers
      // check the grid signal so Stop halts pending jobs, not just live ones.
      let cursor = 0
      const worker = async () => {
        while (cursor < jobs.length) {
          if (signal.aborted) return
          const job = jobs[cursor++]
          const key = cellKey(job.row.id, job.variant.id)
          if (get().cells[key] !== queued[key]) continue
          await get().runCell(job.row, job.variant, metadata)
        }
      }
      await Promise.all(
        Array.from({ length: Math.min(GRID_CONCURRENCY, jobs.length) }, () =>
          worker(),
        ),
      )
    },

    // Keep independent results when editing one row or task. Queued jobs
    // whose cell is removed are skipped by the worker pool.
    reconcile: () => {
      const { variants, rows, scorerConfigIds } = usePlaygroundStore.getState()
      const { cells } = get()
      const next: Results = {}
      for (const [key, cell] of Object.entries(cells)) {
        const request = cell.request
        if (
          request &&
          variants.includes(request.variant) &&
          rows.includes(request.row) &&
          scorerConfigIds === request.scorerConfigIds
        ) {
          next[key] = cell
        } else {
          controllers.get(key)?.abort()
          controllers.delete(key)
        }
      }
      // A chat turn belongs to its request snapshot, even after a model is removed.
      if (Object.keys(cells).length !== Object.keys(next).length)
        set({ cells: next })
    },
    stop: (id) => cancel('runs', id),
    stopAll: () => cancel('runs'),
    stopGrid: () => {
      gridAbort?.abort()
      cancel('cells')
    },
    clear: () => {
      get().stopAll()
      set({ runs: {} })
    },
    clearGrid: () => {
      get().stopGrid()
      set({ cells: {} })
    },
  }
})

/** True while any variant is mid-stream. */
export function useAnyRunning(): boolean {
  return usePlaygroundRunStore((s) => Object.values(s.runs).some(isRunning))
}

/** True while any grid cell is queued, generating, or scoring. */
export function useAnyGridRunning(): boolean {
  return usePlaygroundRunStore((s) =>
    Object.values(s.cells).some(
      (c) =>
        c.status === 'queued' ||
        c.status === 'running' ||
        c.status === 'scoring',
    ),
  )
}

const IDLE_CELL_REF: CellState = { status: 'idle', text: '' }

/** Subscribe to a single grid cell's run state. */
export function useCellState(rowId: string, variantId: string): CellState {
  return usePlaygroundRunStore(
    (s) => s.cells[cellKey(rowId, variantId)] ?? IDLE_CELL_REF,
  )
}

/**
 * Metadata tagged onto every playground completion so the resulting trace is
 * recognisable in /observability/traces and linkable back to its origin.
 * Reads the route search params, so it works from both the page and the topbar.
 */
export function usePlaygroundMetadata(): Record<string, string> {
  const search = useSearch({ strict: false }) as {
    fromTrace?: string
    fromSpan?: string
  }
  return useMemo(() => {
    const metadata: Record<string, string> = {
      'everstack.source': 'playground',
    }
    if (search.fromTrace) metadata['compare_with'] = search.fromTrace
    if (search.fromSpan) metadata['parent_observation_id'] = search.fromSpan
    return metadata
  }, [search.fromTrace, search.fromSpan])
}
