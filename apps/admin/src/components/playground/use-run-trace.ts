import { useQuery } from '@tanstack/react-query'
import { timestampFromDate, create } from '@everstack/client'
import { ListTracesRequestSchema } from '@everstack/proto/everstack/traces/v1/traces_service_pb'
import { getActiveOrgId } from '@/lib/active-org'
import { streamTraces } from '@/server/traces'
import type { CellState } from '@/stores/playground-run-store'

// A completion ID belongs to the provider. Resolve the gateway correlation ID
// only for visible results or an open row, so batches do not fan out queries.
export function useRunTrace(cell?: CellState) {
  return useRequestTrace(
    cell?.status === 'done' ? cell.correlationId : undefined,
  )
}

export function useRequestTrace(id?: string, time?: number) {
  return useQuery({
    queryKey: ['gateway-request-trace', getActiveOrgId(), id, time],
    enabled: !!id,
    staleTime: Infinity,
    retry: 2,
    queryFn: async ({ signal }) => {
      const req = create(ListTracesRequestSchema, {
        from: timestampFromDate(new Date((time ?? Date.now()) - 86400000)),
        to: timestampFromDate(
          new Date(Math.min(Date.now(), (time ?? Date.now()) + 3600000)),
        ),
        limit: 1,
        correlationId: id,
        includeOperational: true,
      })
      for await (const trace of streamTraces(req, { signal })) {
        if (!trace.traceId) continue
        const total = trace.tokenBreakdown?.totalTokens
        return {
          traceId: trace.traceId,
          tokens: total && total > 0n ? Number(total) : undefined,
          // A proto3 scalar zero can also mean no pricing information.
          cost: trace.totalCost > 0 ? trace.totalCost : undefined,
        }
      }
      throw new Error('Trace is not indexed yet')
    },
  }).data
}
