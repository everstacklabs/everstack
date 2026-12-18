import { useCallback, useState } from 'react'
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useActivityEvents, isFailure, eventLabel } from '@/components/deployments/sandbox/events-list'
import { fetchSandboxLogHistory } from '@/hooks/deployments/use-sandbox-log-history'
import {
  ScopeReadError, scopeActivity, scopeLogCounts, scopeLogs, scopeMetrics, scopeUsage,
  type MetricsRange, type ScopeActivity, type ScopeMetrics, type ScopeUsage,
} from '@/server/hosting-scopes'
import type { LogRange, Scope } from './scope'
import { lineLevel, mergeLines, rawLine, type LogRow, type RawLine } from './lines'
import { useLiveLines, type LiveProblem } from './live'

// One adapter per scope level for each shared feature. Narrow scopes read
// the scoped routes; a thing in no project reads today's per-machine
// services. A level with no read for a feature returns `available: false`
// and its slice is hidden, never drawn empty.

export type { LogRow }
/** `action` is the gateway's word for what happened; absent for a machine's own events. */
export type ActivityRow = { id: string; at: string; text: string; tone: 'bad' | 'plain'; action?: string }

type Read<T> = { available: boolean; data?: T; isPending: boolean; isError: boolean; error: Error | null; refetch: () => void }

const off = <T,>(): Read<T> => ({ available: false, isPending: false, isError: false, error: null, refetch: () => {} })

function keyOf(scope: Scope) {
  if (scope.level === 'narrow') return ['narrow', JSON.stringify(scope.resolved.scope)]
  if (scope.level === 'thing') return ['thing', scope.sandboxId]
  return ['instance']
}

/**
 * Who wrote a line. On a thing's own page, which copy ("storefront-1"),
 * numbered by machine id; wider, the thing's name; else a short machine id.
 */
function whoOf(rows: RawLine[], scope: Scope, names: Map<string, string>): LogRow[] {
  const own = scope.level === 'narrow' ? scope.resolved.resource : undefined
  const copies = own ? [...new Set(rows.map((row) => row.machine))].sort() : []
  return rows.map(({ machine, resource, source, ...row }) => {
    if (source !== undefined) return { ...row, who: source }
    if (own) return { ...row, who: copies.length > 1 ? `${own.name.toLowerCase()}-${copies.indexOf(machine) + 1}` : own.name }
    return { ...row, who: names.get(resource ?? '') ?? names.get(machine) ?? machine.slice(0, 8) }
  })
}

const HOUR = 3_600_000
const RANGE_MS: Record<LogRange, number> = { '1h': HOUR, '6h': 6 * HOUR, '24h': 24 * HOUR, '7d': 7 * 24 * HOUR }

/**
 * Where a range starts now. Always sent: without it the gateway reads a
 * day. On the whole minute, so the gateway can reuse a recent count.
 */
function rangeStart(range: LogRange) {
  return new Date(Math.floor((Date.now() - RANGE_MS[range]) / 60_000) * 60_000).toISOString()
}

/** The history reader serves one query at a time: wait for a turn, twice. */
const whenBusy = {
  retry: (count: number, error: Error) => count < 2 && error instanceof ScopeReadError && error.status === 429,
  retryDelay: 2_000,
}

type LogsPage = { rows: RawLine[]; from: string; before?: string; retention?: number }

export type LogsRead = Read<LogRow[]> & {
  /** How many days of lines the gateway keeps, once read. */
  retention?: number
  older?: { load: () => void; loading: boolean }
  /** Why new lines do not follow although Live is on. */
  problem?: LiveProblem
}

export function useScopeLogs(scope: Scope, { limit, range = '1h', live = 0, search = '', errorsOnly = false, names = new Map<string, string>() }: {
  limit?: number; range?: LogRange; live?: number; search?: string; errorsOnly?: boolean; names?: Map<string, string>
} = {}): LogsRead {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const thing = scope.level === 'thing' ? scope : undefined
  const enabled = !!identity?.[2] && (!!narrow || !!thing)
  const key = [...(identity ?? []), ...keyOf(scope), search, errorsOnly]
  const [following, setFollowing] = useState(false)
  const query = useInfiniteQuery({
    queryKey: ['scope-logs', ...key, range],
    enabled,
    staleTime: 10_000,
    // A live stream brings new lines itself; older pages hold still.
    refetchInterval: (q) => (following || (q.state.data?.pages.length ?? 0) > 1 ? false : 15_000),
    ...whenBusy,
    initialPageParam: undefined as { from: string; before: string } | undefined,
    getNextPageParam: (last: LogsPage) => (last.before ? { from: last.from, before: last.before } : undefined),
    queryFn: async ({ signal, pageParam }): Promise<LogsPage> => {
      const from = pageParam?.from ?? rangeStart(range)
      if (narrow) {
        const page = await scopeLogs(signal, narrow.ref, narrow.resolved.scope, {
          from, before: pageParam?.before, search: search || undefined, errors_only: errorsOnly || undefined,
        })
        return { rows: page.rows.map(rawLine), from, before: page.before, retention: page.retention_days }
      }
      const page = await fetchSandboxLogHistory(thing!.sandboxId, { from: new Date(from), to: new Date(), limit: 200 }, signal)
      const rows = (page.rows ?? []).slice().reverse()
        .filter((row) => (!errorsOnly || lineLevel(row.level, row.stream) === 'error') && (!search || row.line.toLowerCase().includes(search.toLowerCase())))
        .map((row) => ({ id: `${row.block_id}:${row.seq}`, ts: row.ts, machine: thing!.sandboxId, source: row.source, level: lineLevel(row.level, row.stream), line: row.line }))
      return { rows, from, retention: page.retention_days }
    },
  })
  const { refetch } = query
  const resync = useCallback(() => void refetch({ cancelRefetch: false }), [refetch])
  const stream = useLiveLines(narrow?.resolved.scope, { on: enabled ? live : 0, id: JSON.stringify(key), search, errorsOnly, resync, onFollowing: setFollowing })
  if (scope.level === 'instance') return off()
  // Names are applied here, not in the read: the overview may land after it.
  const rows = query.data && mergeLines(stream.lines, query.data.pages.flatMap((page) => page.rows))
  return {
    available: true, data: rows && whoOf(rows, scope, names).slice(0, limit), isPending: query.isPending,
    isError: query.isError && !query.data, error: query.error, refetch: query.refetch,
    retention: query.data?.pages[0]?.retention, problem: stream.problem,
    older: query.hasNextPage ? { load: () => void query.fetchNextPage(), loading: query.isFetchingNextPage } : undefined,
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
    refetchInterval: 60_000,
    ...whenBusy,
    queryFn: async ({ signal }) => {
      const { counts } = await scopeLogCounts(signal, narrow!.ref, narrow!.resolved.scope, { from: rangeStart(range) })
      const order = ['instance', 'project', 'environment', 'resource'] as const
      return order.flatMap((level) => {
        const found = counts.find((c) => c.level === level)
        return found ? [{ level, count: found.count, about: found.about }] : []
      })
    },
  })
  if (!narrow) return off()
  return { available: true, data: query.data, isPending: query.isPending, isError: query.isError, error: query.error, refetch: query.refetch }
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

export function useScopeActivity(scope: Scope, limit = 4): Read<ActivityRow[]> {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const query = useQuery({
    queryKey: ['scope-activity', ...(identity ?? []), ...keyOf(scope)],
    enabled: !!identity?.[2] && !!narrow,
    staleTime: 15_000,
    refetchInterval: 30_000,
    retry: false,
    queryFn: async ({ signal }): Promise<ActivityRow[]> => {
      const page = await scopeActivity(signal, narrow!.ref, narrow!.resolved.scope)
      return page.rows.map((row) => ({ id: row.id, at: row.occurred_at, text: activityText(row), tone: row.action === 'release_failed' ? 'bad' : 'plain', action: row.action }))
    },
  })
  // A thing in no project: today's per-machine event history.
  const events = useActivityEvents(scope.level === 'thing' ? scope.sandboxId : undefined)
  if (scope.level === 'thing') {
    const data = events.events.slice(0, limit).map((event): ActivityRow => ({
      id: event.id, at: event.timestamp, text: eventLabel(event), tone: isFailure(event) ? 'bad' : 'plain',
    }))
    return { available: true, data: events.isLoading ? undefined : data, isPending: events.isLoading, isError: !!events.error, error: events.error, refetch: () => {} }
  }
  if (!narrow) return off()
  return { available: true, data: query.data?.slice(0, limit), isPending: query.isPending, isError: query.isError, error: query.error, refetch: query.refetch }
}

export function useScopeMetrics(scope: Scope, range: MetricsRange = '24h'): Read<ScopeMetrics> {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const query = useQuery({
    queryKey: ['scope-metrics', ...(identity ?? []), ...keyOf(scope), range],
    enabled: !!identity?.[2] && !!narrow,
    staleTime: 30_000,
    refetchInterval: 60_000,
    retry: false,
    queryFn: ({ signal }) => scopeMetrics(signal, narrow!.ref, narrow!.resolved.scope, range),
  })
  if (!narrow) return off()
  return { available: true, data: query.data, isPending: query.isPending, isError: query.isError, error: query.error, refetch: query.refetch }
}

export function useScopeUsage(scope: Scope): Read<ScopeUsage> {
  const identity = useHostingIdentity()
  const narrow = scope.level === 'narrow' ? scope : undefined
  const query = useQuery({
    queryKey: ['scope-usage', ...(identity ?? []), ...keyOf(scope)],
    enabled: !!identity?.[2] && !!narrow,
    staleTime: 60_000,
    retry: false,
    queryFn: ({ signal }) => scopeUsage(signal, narrow!.ref, narrow!.resolved.scope),
  })
  if (!narrow) return off()
  return { available: true, data: query.data, isPending: query.isPending, isError: query.isError, error: query.error, refetch: query.refetch }
}
