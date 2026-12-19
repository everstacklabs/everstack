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

/** Lines a stream brought, newest first, and how far they reach. Times are this browser's. */
export type Followed = {
  lines: RawLine[]
  /** A stream is open now. */
  open?: boolean
  /** Everything from here on is followed; history read before it leaves a hole. */
  from?: number
  /** When lines were last let go to keep the list short. */
  dropped?: number
  /** When the stream that brought these ended. Newer history replaces them. */
  ended?: number
}

/** Where lines are missing between the followed ones and history. `sure`: some were let go here. */
export type Cut = { at: number; sure: boolean }

/** Newest first, each line once: a followed line and its history row share an id. */
export function joinLines(followed: Followed, history: RawLine[], read: number): { rows: RawLine[]; cut?: Cut } {
  const { lines, from = 0, dropped = 0, ended = Infinity } = followed
  if (read >= ended) return { rows: history }
  const sure = read < dropped
  const seen = new Set<string>()
  const once = (row: RawLine) => !seen.has(row.id) && seen.add(row.id)
  const newest = (rows: RawLine[]) => rows.sort((a, b) => Date.parse(b.ts) - Date.parse(a.ts))
  if (!sure && read >= from) return { rows: lines.length ? newest([...lines, ...history].filter(once)) : history }
  const above = newest(lines.filter(once))
  return { rows: [...above, ...history.filter(once)], cut: { at: above.length, sure } }
}
