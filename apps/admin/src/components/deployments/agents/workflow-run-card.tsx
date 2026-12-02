import { parseWorkflowRunResult, formatRunDuration } from './workflow-run-result'

const STATUS_DOT: Record<string, string> = {
  running: 'bg-info-solid animate-pulse',
  completed: 'bg-success-solid/70',
  failed: 'bg-danger-solid',
}

const STATUS_LABEL: Record<string, string> = {
  running: 'Running',
  completed: 'Completed',
  failed: 'Failed',
}

/** Compact result for run_workflow / get_workflow_run. Falls back to raw text. */
export function WorkflowRunCard({ result }: { result: string }) {
  const run = parseWorkflowRunResult(result)
  if (!run) {
    return (
      <pre className="rounded bg-black/30 border border-brand-main-800/40 px-3 py-2 text-[11px] font-mono text-white/70 whitespace-pre-wrap break-all light:text-black/70">
        {result}
      </pre>
    )
  }

  return (
    <div className="rounded bg-black/30 border border-brand-main-800/40">
      <div className="flex items-center gap-2 px-3 py-2 text-[11px]">
        <span className={`inline-block w-1.5 h-1.5 rounded-full ${STATUS_DOT[run.status]}`} />
        <span className="text-white/80 light:text-black/80">{STATUS_LABEL[run.status]}</span>
        <span className="text-white/30 light:text-black/30 tabular-nums">{formatRunDuration(run.durationMs)}</span>
        <span className="ml-auto font-mono text-[10px] text-white/25 light:text-black/25 truncate">{run.runId}</span>
      </div>

      {run.nodes.length > 0 && (
        <div className="border-t border-brand-main-800/40">
          {run.nodes.map((node) => (
            <div key={node.id} className="flex items-center gap-2 px-3 py-1 text-[10px]">
              <span className={`inline-block w-1 h-1 rounded-full shrink-0 ${STATUS_DOT[node.status] ?? 'bg-brand-main-400'}`} />
              <span className="font-mono text-white/60 light:text-black/60 truncate">{node.id}</span>
              <span className="text-white/30 light:text-black/30 shrink-0">{node.type}</span>
              {node.error && (
                <span className="text-danger truncate">{node.error}</span>
              )}
              <span className="ml-auto text-white/30 light:text-black/30 tabular-nums shrink-0">
                {formatRunDuration(node.durationMs)}
              </span>
            </div>
          ))}
        </div>
      )}

      {(run.error || run.output || run.message) && (
        <div className="border-t border-brand-main-800/40 px-3 py-2 max-h-40 overflow-y-auto">
          <pre className={`text-[11px] font-mono whitespace-pre-wrap break-all ${run.error ? 'text-danger' : 'text-white/70 light:text-black/70'}`}>
            {run.error || run.output || run.message}
          </pre>
        </div>
      )}
    </div>
  )
}
