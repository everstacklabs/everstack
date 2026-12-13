import type { SandboxUsage, SandboxUsageRequest, SandboxUsageRow } from '@/server/sandbox'

export function computeTime(seconds: string) {
  const n = Number(seconds)
  const hours = Math.floor(n / 3600)
  const minutes = Math.floor(n / 60) % 60
  return [hours && `${hours.toLocaleString()}h`, minutes && `${minutes}m`, n % 60 && `${n % 60}s`]
    .filter(Boolean).join(' ') || '0s'
}

function textCell(value: string) {
  // Quotes alone do not stop spreadsheet applications from evaluating formulas.
  const prefix = /^(?:[\t\r\n]|[\s\u0000-\u001f]*[=+\-@＝＋－＠])/u.test(value) ? "'" : ''
  return `"${prefix}${value.replace(/"/g, '""')}"`
}

function csvRow(row: SandboxUsageRow, snapshot: SandboxUsage) {
  return [
    snapshot.startTime, snapshot.endTime, snapshot.asOf,
    textCell(row.sandboxId), textCell(row.shortCode), textCell(row.name), row.deleted,
    row.runs, row.computeSeconds, row.settledUsd, row.estimatedUsd, row.totalUsd, row.hasEstimate,
  ].join(',')
}

export async function usageCsv(
  snapshot: SandboxUsage,
  filters: Pick<SandboxUsageRequest, 'month' | 'sort'>,
  fetchPage: (request: SandboxUsageRequest, signal: AbortSignal) => Promise<SandboxUsage>,
  signal: AbortSignal,
) {
  const { total, asOf, revision } = snapshot
  const lines = ['start_utc,end_exclusive_utc,as_of_utc,sandbox_id,short_code,name,deleted,runs,compute_seconds,recorded_usd,estimated_usd,total_usd,has_estimate']
  const seen = new Set<string>()
  while (seen.size < total) {
    signal.throwIfAborted()
    const page = await fetchPage({ ...filters, offset: seen.size, limit: 250, asOf, revision }, signal)
    if (page.revision !== revision || page.asOf !== asOf || page.total !== total ||
        page.startTime !== snapshot.startTime || page.endTime !== snapshot.endTime || !page.rows.length) {
      throw new Error('Usage changed during export')
    }
    for (const row of page.rows) {
      if (!row.sandboxId || seen.has(row.sandboxId) || seen.size >= total) {
        throw new Error('Inconsistent usage rows')
      }
      seen.add(row.sandboxId)
      lines.push(csvRow(row, snapshot))
    }
  }
  signal.throwIfAborted()
  return lines.join('\r\n') + '\r\n'
}
