import type { CellState } from '@/stores/playground-run-store'
import { formatCost } from '@/utils/trace-formatters'
import type { useRunTrace } from './use-run-trace'

export function RunUsage({
  cell,
  summary,
}: {
  cell: CellState
  summary: ReturnType<typeof useRunTrace>
}) {
  const tokens = cell.tokens ?? summary?.tokens
  return (
    <>
      {tokens != null && <span>{tokens.toLocaleString()} tokens</span>}
      {cell.status === 'done' && (
        <span
          title={
            summary?.cost != null
              ? 'Total cost reported by the trace'
              : 'No cost reported for this request'
          }
        >
          {summary?.cost != null
            ? formatCost(summary.cost)
            : 'Cost unavailable'}
        </span>
      )}
    </>
  )
}
