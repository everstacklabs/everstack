/**
 * failure-clusters: group failing traces into named failure modes (D3).
 *
 * No incumbent makes "what's going wrong, grouped" first-class — they leave you
 * to read traces one by one. This is the heuristic core: normalize each error
 * into a fingerprint (strip ids/numbers/paths/quoted strings, à la Sentry) and
 * group. A semantic/embedding clustering pass is a backend follow-up; this is
 * the cheap, deterministic version that already turns a wall of errors into a
 * ranked list of failure modes with sample traces to drill into.
 */

export interface FailureCluster {
  signature: string // normalized fingerprint (the cluster key)
  label: string // a representative raw message
  count: number
  sampleTraceIds: string[] // up to 5 examples to open
  spanNames: string[] // distinct span names involved
}

export interface FailureRow {
  traceId: string
  error?: string
  statusMessage?: string
  spanName?: string
}

const UUID_RE = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gi

/** Reduce an error message to a stable fingerprint that ignores volatile bits. */
export function normalizeErrorSignature(msg: string): string {
  return msg
    .replace(UUID_RE, '<uuid>')
    .replace(/0x[0-9a-f]+/gi, '<hex>')
    .replace(/\b\d+(\.\d+)?\b/g, '<n>')
    .replace(/\/[\w./-]+/g, '<path>')
    .replace(/"[^"]*"/g, '"<str>"')
    .replace(/'[^']*'/g, "'<str>'")
    .replace(/\s+/g, ' ')
    .trim()
    .toLowerCase()
    .slice(0, 200)
}

/** Cluster failing rows by normalized error signature, ranked by frequency. */
export function clusterFailures(rows: FailureRow[]): FailureCluster[] {
  const map = new Map<string, FailureCluster>()
  for (const r of rows) {
    const msg = (r.error || r.statusMessage || '').trim()
    if (!msg) continue
    const signature = normalizeErrorSignature(msg) || '(empty)'
    let c = map.get(signature)
    if (!c) {
      c = { signature, label: msg, count: 0, sampleTraceIds: [], spanNames: [] }
      map.set(signature, c)
    }
    c.count++
    if (r.traceId && c.sampleTraceIds.length < 5 && !c.sampleTraceIds.includes(r.traceId)) {
      c.sampleTraceIds.push(r.traceId)
    }
    if (r.spanName && !c.spanNames.includes(r.spanName)) c.spanNames.push(r.spanName)
  }
  return [...map.values()].sort((a, b) => b.count - a.count)
}
