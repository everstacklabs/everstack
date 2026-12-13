import { compileToClauses } from './clauses'
import { parseEsql } from './parse'
import { toSearchPatch } from './to-search'

const csv = (value?: string) =>
  value
    ?.split(',')
    .map((s) => s.trim())
    .filter(Boolean) ?? []

// Resolve the filter bar and saved/direct URLs identically. The canonical q
// owns the flat fields when present, including fields removed from a saved URL.
// Keep this serializable for React Query; convert durations to bigint at the RPC.
export function traceListFilters(search: Record<string, string | undefined>) {
  const q = search.q?.trim()
  const parsed = q ? parseEsql(q) : undefined
  const compiled = parsed?.ok ? compileToClauses(parsed.query) : undefined
  const params = compiled ? toSearchPatch(compiled.params) : search
  let error = parsed && !parsed.ok ? parsed.errors[0] : null
  if (compiled?.unsupported.length) error = 'Unsupported trace filter'
  const list = (key: 'tags' | 'metadata') => {
    // Preserve quoted commas in canonical filters. Legacy URLs use CSV.
    const values = compiled?.params[key]
    return Array.isArray(values) ? values.map(String) : csv(params[key])
  }
  const numeric = (value?: string, scale = 1) => {
    if (!value) return undefined
    const number = Number(value) * scale
    if (!Number.isFinite(number)) {
      error = 'Invalid numeric trace filter'
      return undefined
    }
    return scale === 1 ? number : Math.round(number)
  }
  const fields = {
    model: params.model,
    provider: params.provider,
    statusCode: params.statusCode?.toUpperCase(),
    // Bare correlationId links from Logs auto-open the trace in context.
    correlationId: q ? params.correlationId : undefined,
    userId: params.userId,
    sessionId: params.sessionId,
    threadId: params.threadId,
    query: params.query,
    environment: params.environment,
    tags: list('tags'),
    metadata: list('metadata'),
    minCost: numeric(params.minCost),
    maxCost: numeric(params.maxCost),
    includeOperational: search.showOperational === 'true',
    filters: compiled?.clauses ?? [],
  }
  const minDurationNs = numeric(params.minDuration, 1_000_000)
  const maxDurationNs = numeric(params.maxDuration, 1_000_000)
  return { fields, minDurationNs, maxDurationNs, error }
}
