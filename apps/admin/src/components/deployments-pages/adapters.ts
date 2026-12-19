import { useCallback, useEffect, useRef, useState } from 'react'
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useActivityEvents, isFailure, eventLabel } from '@/components/deployments/sandbox/events-list'
import { fetchSandboxLogHistory } from '@/hooks/deployments/use-sandbox-log-history'
import {
  scopeActivity, scopeLogCounts, scopeLogs, scopeMetrics, scopeUsage,
  type MetricsRange, type NumberedMetrics, type ScopeActivity, type ScopeUsage,
} from '@/server/hosting-scopes'
import type { SandboxLogFilter } from '@/utils/esql/sandbox-logs'
import type { LogRange, Scope } from './scope'
import { joinLines, lineLevel, rawLine, type Cut, type LogRow, type RawLine } from './lines'
import { useLiveLines, type LiveProblem } from './live'
import { every, patient, settle, useGoneCheck, type Read } from './reads'

// One adapter per scope level for each shared feature. Narrow scopes read
// the scoped routes; a thing in no project reads today's per-machine
// services. A level with no read for a feature returns `available: false`
// and its slice is hidden, never drawn empty.

export type { LogRow }
/** `action` is the gateway's word for what happened; absent for a machine's own events. */
export type ActivityRow = { id: string; at: string; text: string; tone: 'bad' | 'plain'; action?: string }

const off = <T,>(): Read<T> => ({ available: false, isPending: false, isError: false, error: null, refetch: () => {} })

function keyOf(scope: Scope) {
  if (scope.level === 'narrow') return ['narrow', JSON.stringify(scope.resolved.scope)]
  if (scope.level === 'thing') return ['thing', scope.sandboxId]
  return ['instance']
}

/**
 * Who wrote a line. On a thing's own page, which copy ("storefront-1"),
 * by the number its machine was given with the metrics; wider, the thing's
 * name; else a short machine id.
 */
function whoOf(rows: RawLine[], scope: Scope, names: Map<string, string>, copies: Record<string, number> | undefined): LogRow[] {
  const own = scope.level === 'narrow' ? scope.resolved.resource : undefined
  const several = !!copies && Object.keys(copies).length > 1
  return rows.map(({ machine, resource, source, ...row }) => {
    if (source !== undefined) return { ...row, who: source }
    // A copy that is gone has no number: its id, never another copy's name.
    if (own && several) return { ...row, who: copies[machine] ? `${own.name.toLowerCase()}-${copies[machine]}` : machine.slice(0, 8) }
    if (own) return { ...row, who: own.name }
    return { ...row, who: names.get(resource ?? '') ?? names.get(machine) ?? machine.slice(0, 8) }
  })
}

const HOUR = 3_600_000
/** How often each is read again. */
const LOGS_EVERY = 15_000
const COUNTS_EVERY = 60_000
const ACTIVITY_EVERY = 30_000
const METRICS_EVERY = 60_000
const USAGE_FRESH = 60_000
const RANGE_MS: Record<LogRange, number> = { '1h': HOUR, '6h': 6 * HOUR, '24h': 24 * HOUR, '7d': 7 * 24 * HOUR }

/**
 * Where a range starts now. Always sent: without it the gateway reads a
 * day. On the whole minute, so the gateway can reuse a recent count.
 */
function rangeStart(range: LogRange) {
  return new Date(Math.floor((Date.now() - RANGE_MS[range]) / 60_000) * 60_000).toISOString()
}

/** `read`: when this page was asked for, by this browser's clock. */
type LogsPage = { read: number; rows: RawLine[]; from: string; to?: string; before?: string; retention?: number }

/** A loose thing's history is searched by the gateway too, not only in the page held here. */
function historyFilter(search: string, errorsOnly: boolean): SandboxLogFilter {
  const terms: SandboxLogFilter[number] = [
    ...(search ? [{ field: 'text', op: 'contains' as const, value: search }] : []),
    ...(errorsOnly ? [{ field: 'level', op: '=' as const, value: 'error' }] : []),
  ]
  return terms.length ? [terms] : []
}

export type LogsRead = Read<LogRow[]> & {
  /** How many days of lines the gateway keeps, once read. */
  retention?: number
  older?: { load: () => void; loading: boolean; failed: boolean }
  /** The rows are the last answer's, held while a new search or range loads. */
  holding?: boolean
  /** Why new lines do not follow although Live is on. */
  problem?: LiveProblem
  /** Lines are missing before the row at `cut.at`. */
  cut?: Cut
}

export function useScopeLogs(scope: Scope, { limit, range = '1h', live = 0, search = '', errorsOnly = false, names = new Map<string, string>() }: {
  limit?: number; range?: LogRange; live?: number; search?: string; errorsOnly?: boolean; names?: Map<string, string>
} = {}): LogsRead {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const thing = scope.level === 'thing' ? scope : undefined
  const enabled = !!identity?.[2] && (!!narrow || !!thing)
  const where = ['scope-logs', ...(identity ?? []), ...keyOf(scope)]
  const [running, setRunning] = useState(false)
  const query = useInfiniteQuery({
    queryKey: [...where, search, errorsOnly, range],
    enabled,
    staleTime: 10_000,
    ...patient,
    // Live brings new lines and has history read itself; older pages hold still.
    refetchInterval: (q) => (running || (q.state.data?.pages.length ?? 0) > 1 ? false : every(LOGS_EVERY)(q)),
    // A new search or range keeps the last lines while it loads, but only
    // ever this person's lines of this same scope.
    placeholderData: (last, from) => (JSON.stringify(from?.queryKey.slice(0, where.length)) === JSON.stringify(where) ? last : undefined),
    initialPageParam: undefined as { from: string; to?: string; before: string } | undefined,
    getNextPageParam: (last: LogsPage) => (last.before ? { from: last.from, to: last.to, before: last.before } : undefined),
    queryFn: async ({ signal, pageParam }): Promise<LogsPage> => {
      const from = pageParam?.from ?? rangeStart(range)
      const read = Date.now()
      if (narrow) {
        const page = await scopeLogs(signal, narrow.ref, narrow.resolved.scope, {
          from, before: pageParam?.before, search: search || undefined, errors_only: errorsOnly || undefined,
        })
        return { read, rows: page.rows.map(rawLine), from, before: page.before, retention: page.retention_days }
      }
      // A page token belongs to one exact range, so older pages repeat it.
      const to = pageParam?.to ?? new Date().toISOString()
      const page = await fetchSandboxLogHistory(thing!.sandboxId, {
        from: new Date(from), to: new Date(to), cursor: pageParam?.before, limit: 200, filter: historyFilter(search, errorsOnly),
      }, signal)
      // Newest first, as the gateway sends them. A match returns its whole
      // block, so the lines are matched here as well.
      const rows = (page.rows ?? [])
        .filter((row) => (!errorsOnly || lineLevel(row.level, row.stream) === 'error') && (!search || row.line.toLowerCase().includes(search.toLowerCase())))
        .map((row) => ({ id: `${row.block_id}:${row.seq}`, ts: row.ts, machine: thing!.sandboxId, source: row.source, level: lineLevel(row.level, row.stream), line: row.line }))
      return { read, rows, from, to, before: page.has_more ? page.next_cursor : undefined, retention: page.retention_days }
    },
  })
  useGoneCheck(query.error)
  // Which copy is which comes with the metrics; only a thing's own lines need it.
  const copies = useScopeMetrics(narrow?.resolved.resource ? scope : { level: 'instance' }).data?.copies
  const { refetch } = query
  const resync = useCallback((anew: boolean) => void refetch({ cancelRefetch: anew }), [refetch])
  const read = settle(query, query.data?.pages.flatMap((page) => page.rows), LOGS_EVERY)
  const stream = useLiveLines(narrow?.resolved.scope, {
    on: enabled && !read.refused ? live : 0, id: JSON.stringify([...where, search, errorsOnly]), search, errorsOnly, resync, onRunning: setRunning,
  })
  const holding = query.isPlaceholderData
  const at = query.data?.pages[0]?.read ?? 0
  const joined = read.data && (holding ? { rows: read.data } : joinLines(stream, read.data, at))
  // The history here is older than what the stream repeats: keep asking until it is not.
  const behind = !!joined && !holding && !!stream.open && at < (stream.from ?? 0)
  useEffect(() => {
    if (!behind) return
    const timer = setInterval(() => resync(false), LOGS_EVERY)
    return () => clearInterval(timer)
  }, [behind, resync])
  // Switching Live off lets go of what it brought: history has it.
  const was = useRef(live)
  useEffect(() => {
    if (was.current && !live && enabled) resync(true)
    was.current = live
  }, [live, enabled, resync])
  if (scope.level === 'instance') return off()
  // While history is on its way for the first time since, nothing is known to be missing.
  const cut = joined?.cut && (joined.cut.sure || query.isError || !query.isFetching) ? joined.cut : undefined
  return {
    ...read,
    // An open stream is current whatever history says.
    lastRead: stream.open ? undefined : read.lastRead,
    // Names are applied here, not in the read: the overview may land after it.
    data: joined && whoOf(joined.rows, scope, names, copies).slice(0, limit),
    cut, holding, retention: query.data?.pages[0]?.retention, problem: stream.problem,
    older: query.hasNextPage && !holding
      ? { load: () => void query.fetchNextPage(), loading: query.isFetchingNextPage, failed: query.isFetchNextPageError } : undefined,
  }
}

export type TrailStep = { level: 'instance' | 'project' | 'environment' | 'resource'; count: number | null; about: boolean }

/** The count trail for Logs, widest first. Only narrow scopes count. */
export function useLogTrail(scope: Scope, range: LogRange = '1h'): Read<TrailStep[]> {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const query = useQuery({
    queryKey: ['scope-log-counts', ...(identity ?? []), ...keyOf(scope), range],
    enabled: !!identity?.[2] && !!narrow,
    staleTime: 30_000,
    ...patient,
    refetchInterval: every(COUNTS_EVERY),
    queryFn: async ({ signal }) => {
      const { counts } = await scopeLogCounts(signal, narrow!.ref, narrow!.resolved.scope, { from: rangeStart(range) })
      const order = ['instance', 'project', 'environment', 'resource'] as const
      return order.flatMap((level) => {
        const found = counts.find((c) => c.level === level)
        return found ? [{ level, count: found.count, about: found.about }] : []
      })
    },
  })
  useGoneCheck(query.error)
  return narrow ? settle(query, query.data, COUNTS_EVERY) : off()
}

const verbs: Record<string, string> = {
  resource_added: 'added', resource_removed: 'removed', release_served: 'shipped', release_failed: 'shipped a release that failed on',
  database_linked: 'linked a database to', database_unlinked: 'unlinked a database from', variable_changed: 'changed',
}

/** "Mira shipped Storefront", "Ada changed SMTP_HOST on Storefront". Customer text, shown masked. */
export function activityText(row: ScopeActivity): string {
  const verb = verbs[row.action] ?? 'updated'
  const actor = row.actor_name || 'Someone'
  if (row.action === 'variable_changed' && row.variable_name) return `${actor} changed ${row.variable_name} on ${row.component_name}`
  return `${actor} ${verb} ${row.component_name}`.trim()
}

/** `more`: there is older activity than the rows given. */
export function useScopeActivity(scope: Scope, limit = 4): Read<ActivityRow[]> & { more?: boolean } {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const query = useQuery({
    queryKey: ['scope-activity', ...(identity ?? []), ...keyOf(scope)],
    enabled: !!identity?.[2] && !!narrow,
    staleTime: 15_000,
    ...patient,
    refetchInterval: every(ACTIVITY_EVERY),
    queryFn: async ({ signal }): Promise<{ rows: ActivityRow[]; more: boolean }> => {
      const page = await scopeActivity(signal, narrow!.ref, narrow!.resolved.scope)
      const rows = page.rows.map((row) => ({ id: row.id, at: row.occurred_at, text: activityText(row), tone: row.action === 'release_failed' ? 'bad' as const : 'plain' as const, action: row.action }))
      return { rows, more: !!page.before }
    },
  })
  useGoneCheck(query.error)
  // A thing in no project: today's per-machine event history.
  const events = useActivityEvents(scope.level === 'thing' ? scope.sandboxId : undefined)
  if (scope.level === 'thing') {
    const data = events.events.slice(0, limit).map((event): ActivityRow => ({
      id: event.id, at: event.timestamp, text: eventLabel(event), tone: isFailure(event) ? 'bad' : 'plain',
    }))
    return { available: true, data: events.isLoading ? undefined : data, isPending: events.isLoading, isError: !!events.error && !data.length, error: events.error, refetch: () => {}, more: events.total > limit }
  }
  if (!narrow) return off()
  return { ...settle(query, query.data?.rows.slice(0, limit), ACTIVITY_EVERY), more: !!query.data && (query.data.more || query.data.rows.length > limit) }
}

/** Numbers copies by machine id the first time, and gives each new one the next number. */
function numberCopies(machines: { sandbox_id: string }[], before: Record<string, number> = {}) {
  const copies = { ...before }
  let next = Math.max(0, ...Object.values(copies)) + 1
  for (const id of machines.map((m) => m.sandbox_id).sort()) copies[id] ??= next++
  return copies
}

export function useScopeMetrics(scope: Scope, range: MetricsRange = '24h'): Read<NumberedMetrics> {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const query = useQuery({
    queryKey: ['scope-metrics', ...(identity ?? []), ...keyOf(scope), range],
    enabled: !!identity?.[2] && !!narrow,
    staleTime: 30_000,
    ...patient,
    refetchInterval: every(METRICS_EVERY),
    queryFn: async ({ signal, client, queryKey }): Promise<NumberedMetrics> => {
      const metrics = await scopeMetrics(signal, narrow!.ref, narrow!.resolved.scope, range)
      return { ...metrics, copies: numberCopies(metrics.machines, client.getQueryData<NumberedMetrics>(queryKey)?.copies) }
    },
  })
  useGoneCheck(query.error)
  return narrow ? settle(query, query.data, METRICS_EVERY) : off()
}

export function useScopeUsage(scope: Scope): Read<ScopeUsage> {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const query = useQuery({
    queryKey: ['scope-usage', ...(identity ?? []), ...keyOf(scope)],
    enabled: !!identity?.[2] && !!narrow,
    staleTime: USAGE_FRESH,
    ...patient,
    queryFn: ({ signal }) => scopeUsage(signal, narrow!.ref, narrow!.resolved.scope),
  })
  useGoneCheck(query.error)
  return narrow ? settle(query, query.data, USAGE_FRESH) : off()
}
