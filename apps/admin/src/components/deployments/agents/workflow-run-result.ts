/** Parsed result of the run_workflow / get_workflow_run agent tools. */
export interface WorkflowRunNode {
  id: string
  type: string
  status: string
  durationMs: number
  error: string
}

export interface WorkflowRunResult {
  runId: string
  status: 'running' | 'completed' | 'failed'
  output: string
  error: string
  durationMs: number
  message: string
  nodes: WorkflowRunNode[]
}

function str(v: unknown): string {
  if (typeof v === 'string') return v
  if (v == null) return ''
  return typeof v === 'object' ? JSON.stringify(v) : String(v)
}

function num(v: unknown): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : 0
}

/** Returns null when the text is not a workflow run result (e.g. a plain error string). */
export function parseWorkflowRunResult(text: string | undefined): WorkflowRunResult | null {
  if (!text) return null
  let raw: unknown
  try {
    raw = JSON.parse(text)
  } catch {
    return null
  }
  if (!raw || typeof raw !== 'object') return null
  const r = raw as Record<string, unknown>
  if (typeof r.run_id !== 'string' || typeof r.status !== 'string') return null
  const status =
    r.status === 'running' || r.status === 'completed' ? r.status : 'failed'
  const nodes = Array.isArray(r.nodes)
    ? r.nodes
        .filter((n): n is Record<string, unknown> => !!n && typeof n === 'object')
        .map((n) => ({
          id: str(n.id),
          type: str(n.type),
          status: str(n.status),
          durationMs: num(n.duration_ms),
          error: str(n.error),
        }))
    : []
  return {
    runId: r.run_id,
    status,
    output: str(r.output),
    error: str(r.error),
    durationMs: num(r.duration_ms),
    message: str(r.message),
    nodes,
  }
}

export function formatRunDuration(ms: number): string {
  if (!ms) return '-'
  if (ms < 1000) return `${ms}ms`
  return `${(ms / 1000).toFixed(1)}s`
}
