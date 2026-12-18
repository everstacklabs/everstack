import type { ScopeLine } from '@/server/hosting-scopes'

export type LogRow = { id: string; ts: string; who: string; level: 'error' | 'warn' | 'info'; line: string }

/** A line before it is said who wrote it: the names may land after it. */
export type RawLine = Omit<LogRow, 'who'> & { machine: string; resource?: string; source?: string }

export function lineLevel(level: string, stream: string): LogRow['level'] {
  if (level === 'error' || stream === 'stderr') return 'error'
  if (level === 'warn' || level === 'warning') return 'warn'
  return 'info'
}

export function rawLine(row: ScopeLine): RawLine {
  return { id: row.id, ts: row.ts, machine: row.sandbox_id, resource: row.resource_id, level: lineLevel(row.level, row.stream), line: row.line }
}

/** Newest first, each line once: a live line and its history row share an id. */
export function mergeLines(live: RawLine[], history: RawLine[]) {
  if (!live.length) return history
  const seen = new Set<string>()
  return [...live, ...history]
    .filter((row) => !seen.has(row.id) && seen.add(row.id))
    .sort((a, b) => Date.parse(b.ts) - Date.parse(a.ts))
}
