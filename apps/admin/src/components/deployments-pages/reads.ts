import { useEffect } from 'react'
import { useQueryClient, type Query } from '@tanstack/react-query'
import { ScopeMismatchError, ScopeNotFoundError, ScopeReadError } from '@/server/hosting-scopes'

// How every scoped read behaves when it fails, in one place:
// - a failed refresh keeps what is on screen, and once that is old, when
//   it was read;
// - a 403 hides the slice and ends its polling;
// - a 404, or an answer for another scope, clears it and has the page
//   look its scope up again;
// - a 429 waits for the time the gateway names.

export type Read<T> = {
  /** False where this scope has no such read: the slice is hidden. */
  available: boolean
  /** This caller may not read it here, or the instance keeps none of it. */
  refused?: boolean
  data?: T
  isPending: boolean
  isError: boolean
  error: Error | null
  /** When `data` was read, once refreshes fail and it is older than it should be. */
  lastRead?: number
  refetch: () => void
}

/** The log history reader of a loose thing carries its reason beside the error. */
const reason = (error: unknown) => (error as { detail?: { kind?: string } } | null)?.detail?.kind

export function refused(error: unknown) {
  return (error instanceof ScopeReadError && error.status === 403) || reason(error) === 'forbidden'
}

export function gone(error: unknown) {
  return error instanceof ScopeNotFoundError || error instanceof ScopeMismatchError || reason(error) === 'not-found'
}

const BUSY_WAIT = 2_000

/** Asks again twice when the gateway is busy; everything else waits for the next poll. */
export const patient = {
  retry: (count: number, error: Error) => count < 2 && error instanceof ScopeReadError && error.status === 429,
  retryDelay: (_: number, error: Error) => (error instanceof ScopeReadError && error.retryAfter) || BUSY_WAIT,
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  refetchOnWindowFocus: (query: Query<any, any, any, any>) => !refused(query.state.error),
}

/** Polls every `ms`, until this caller is refused. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export const every = (ms: number) => (query: Query<any, any, any, any>) => (refused(query.state.error) ? false as const : ms)

type Settling = { data: unknown; dataUpdatedAt: number; isPending: boolean; isError: boolean; isPaused: boolean; error: Error | null; refetch: () => unknown }

/** `ms`: how often this is read again while all is well. */
export function settle<T>(query: Settling, data: T | undefined, ms: number): Read<T> {
  const lost = refused(query.error) || gone(query.error)
  const failing = !lost && data !== undefined && (query.isError || query.isPaused)
  return {
    lastRead: failing && Date.now() - query.dataUpdatedAt > ms ? query.dataUpdatedAt : undefined,
    available: true, refused: refused(query.error), data: lost ? undefined : data, isPending: query.isPending,
    isError: query.isError && (lost || query.data === undefined), error: query.error, refetch: () => void query.refetch(),
  }
}

/** A read that finds its scope gone has the page look it up again, so the whole page agrees. */
export function useGoneCheck(error: Error | null) {
  const client = useQueryClient()
  useEffect(() => {
    if (gone(error)) void client.invalidateQueries({ queryKey: ['scope-resolve'] })
  }, [error, client])
}
