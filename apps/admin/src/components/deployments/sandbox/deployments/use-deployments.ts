/**
 * A sandbox's application and its deployments, read from the gateway. One
 * query holds every loaded page of history; its first page is the
 * application itself (state, URL, health, replicas) and is refetched while
 * a deployment is running.
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { queryOptions, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { useCurrentWorkspace, useSession, useWorkspaceMembers } from '@/hooks/auth'
import {
  sandboxApp,
  sandboxAppCapabilities,
  sandboxRelease,
  sandboxReleaseLogs,
  SandboxAppError,
  type AppAction,
  type ReleaseAction,
  type ReleaseLogLine,
} from '@/server/sandbox-app'
import { mergeHistory, releaseIsBusy } from './release-model'
import { databaseKey } from './use-databases'

const PAGE_SIZE = 25

const appKey = (sandboxId: string) => ['sandbox-app', getApiBaseUrl(), getActiveOrgId(), sandboxId] as const
const deploymentsKey = (sandboxId: string) => [...appKey(sandboxId), 'deployments'] as const

/** What this gateway and plan can do for the sandbox's deployments. */
export function deployCapabilitiesOptions(sandboxId: string, strict = true) {
  return queryOptions({
    queryKey: ['sandbox-app-capability', getApiBaseUrl(), getActiveOrgId(), sandboxId, strict],
    enabled: !!sandboxId,
    queryFn: ({ signal }) => sandboxAppCapabilities(sandboxId, signal, strict),
    staleTime: 60_000,
    retry: false,
  })
}

export function useDeployCapabilities(sandboxId: string, { watch = false } = {}) {
  return useQuery({
    ...deployCapabilitiesOptions(sandboxId, useHostingRedesign()),
    ...(watch && { refetchInterval: 30_000 }),
  })
}

export function useDeployments(sandboxId: string, { verify = false } = {}) {
  const query = useInfiniteQuery({
    queryKey: deploymentsKey(sandboxId),
    enabled: !!sandboxId,
    queryFn: ({ pageParam, signal }) =>
      sandboxApp(sandboxId, undefined, signal, { cursor: pageParam || undefined, limit: PAGE_SIZE }),
    initialPageParam: '',
    ...(verify && { refetchOnMount: 'always' as const }),
    getNextPageParam: (last) => last.next_cursor || undefined,
    retry: false,
    refetchInterval: (q) => {
      const first = q.state.data?.pages[0]
      return first?.pending_release ? 2500 : first?.published ? 15_000 : verify && first ? 30_000 : false
    },
  })
  const pages = query.data?.pages
  const releases = useMemo(() => mergeHistory(pages ?? []), [pages])
  return {
    /** The application: state, URL, health and replicas. Undefined until the first page lands. */
    app: pages?.[0],
    /** Every loaded deployment, newest first. */
    releases,
    isLoading: query.isLoading,
    error: query.error,
    refetch: () => void query.refetch(),
    isFetching: query.isFetching,
    /** The history has been read since this page opened, so what it lacks is really missing. */
    isFresh: query.isFetchedAfterMount,
    hasOlder: query.hasNextPage,
    loadOlder: () => {
      if (query.hasNextPage && !query.isFetchingNextPage) void query.fetchNextPage()
    },
    isLoadingOlder: query.isFetchingNextPage,
  }
}

/**
 * One deployment by id, read on its own so it is found wherever it sits in
 * history. The application comes from the first page of history, which also
 * says whether this release is the one serving traffic.
 */
export function useDeployment(sandboxId: string, releaseId: string, { verify = false } = {}) {
  const deployments = useDeployments(sandboxId, { verify })
  const single = useQuery({
    // Under the application's key, so a deploy or a rollback refreshes it.
    queryKey: [...appKey(sandboxId), 'release', releaseId],
    queryFn: ({ signal }) => sandboxRelease(sandboxId, releaseId, signal),
    enabled: !!sandboxId && !!releaseId,
    ...(verify && { refetchOnMount: 'always' as const }),
    retry: false,
    refetchInterval: (q) => (q.state.data && releaseIsBusy(q.state.data) ? 2500 : verify && q.state.data ? 30_000 : false),
  })
  const listed = releaseId ? deployments.releases.find((item) => item.id === releaseId) : undefined
  // The history's row for the current release carries the health the gateway just probed.
  const current = !!listed && deployments.app?.active_release === releaseId
  const missing = verify && single.isSuccess && single.data === null
  const release = missing ? undefined : (current ? listed : single.data) ?? listed
  const error = deployments.error ?? (release && !verify ? null : single.error)
  return {
    ...deployments,
    release,
    verified: deployments.isFresh && (!releaseId || single.isFetchedAfterMount),
    error,
    refetch: () => {
      deployments.refetch()
      if (releaseId) void single.refetch()
    },
    isFetching: deployments.isFetching || single.isFetching,
    /** Still looking: the release or the application has not been read yet. */
    searching: !release && !error && (deployments.isLoading || single.isLoading),
  }
}

type ReleaseLogs = {
  status: 'idle' | 'loading' | 'ready' | 'error'
  /** Oldest first. */
  lines: ReleaseLogLine[]
  error: Error | null
}

const NO_LOGS: ReleaseLogs = { status: 'idle', lines: [], error: null }
const LOG_POLL_MS = 2000

const pause = (ms: number, signal: AbortSignal) =>
  new Promise<void>((resolve) => {
    const id = window.setTimeout(resolve, ms)
    signal.addEventListener('abort', () => {
      window.clearTimeout(id)
      resolve()
    })
  })

/**
 * What a release's commands printed. Pages are read from the start with the
 * gateway's cursor; while the release is queued or building the end is
 * polled, and once it has finished the rest is read and the polling stops.
 */
export function useReleaseLogs(sandboxId: string, releaseId: string, { enabled, live }: { enabled: boolean; live: boolean }) {
  const [state, setState] = useState<ReleaseLogs & { key: string }>({ ...NO_LOGS, key: '' })
  const [attempt, setAttempt] = useState(0)
  const liveRef = useRef(live)
  liveRef.current = live
  const key = JSON.stringify([getApiBaseUrl(), getActiveOrgId(), sandboxId, releaseId])

  useEffect(() => {
    if (!enabled || !releaseId) return
    const controller = new AbortController()
    const { signal } = controller
    let cursor = ''
    let lines: ReleaseLogLine[] = []
    const seen = new Set<string>()
    setState((prev) => (prev.key === key && prev.lines.length > 0 ? { ...prev, error: null, status: 'ready' } : { ...NO_LOGS, status: 'loading', key }))
    void (async () => {
      let restarted = false
      while (!signal.aborted) {
        // A read that starts after the release finished has all of its output.
        const last = !liveRef.current
        try {
          const page = await sandboxReleaseLogs(sandboxId, releaseId, cursor || undefined, signal)
          if (signal.aborted) return
          const fresh = page.lines.filter((line) => !line.cursor || !seen.has(line.cursor))
          for (const line of fresh) if (line.cursor) seen.add(line.cursor)
          // The first read replaces what an earlier attempt left on screen.
          if (fresh.length > 0 || !cursor) lines = cursor ? [...lines, ...fresh] : fresh
          cursor = page.next_cursor
          setState({ status: 'ready', lines, error: null, key })
          if (page.has_more) continue
          if (last) return
        } catch (error) {
          if (signal.aborted) return
          // A cursor the gateway no longer accepts: read the output again from the start.
          if (error instanceof SandboxAppError && error.status === 400 && cursor && !restarted) {
            restarted = true
            cursor = ''
            seen.clear()
            continue
          }
          setState({ status: 'error', lines, error: error instanceof Error ? error : new Error('Unable to load the build output.'), key })
          return
        }
        await pause(LOG_POLL_MS, signal)
      }
    })()
    return () => controller.abort()
  }, [sandboxId, releaseId, enabled, key, attempt])

  const current = state.key === key ? state : NO_LOGS
  return {
    status: enabled && current.status === 'idle' ? ('loading' as const) : current.status,
    lines: current.lines,
    error: current.error,
    retry: () => setAttempt((n) => n + 1),
  }
}

/** Only non-release actions can go through the mutation cache. */
export function useDeploymentAction(sandboxId: string) {
  const cache = useQueryClient()
  return useMutation({
    mutationFn: (action: Exclude<AppAction, ReleaseAction>) => sandboxApp(sandboxId, action),
    onSuccess: () => {
      void cache.invalidateQueries({ queryKey: databaseKey(), exact: true })
      return cache.invalidateQueries({ queryKey: appKey(sandboxId) })
    },
  })
}

/** A release can carry credentials. Keep its payload out of React Query, including on failure. */
export function useReleaseSubmit(sandboxId: string, onDone: (releaseId: string | undefined) => void, verifyLinks?: () => Promise<boolean>) {
  const cache = useQueryClient()
  const [isPending, setPending] = useState(false)
  const [error, setError] = useState<Error | null>(null)
  const inFlight = useRef(false)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => { mounted.current = false }
  }, [])

  const submit = async (action: ReleaseAction) => {
    if (inFlight.current) return
    inFlight.current = true
    setPending(true)
    setError(null)
    try {
      if (verifyLinks) {
        const valid = await verifyLinks()
        if (!valid || !mounted.current) return
      }
      const data = await sandboxApp(sandboxId, action)
      void cache.invalidateQueries({ queryKey: databaseKey(), exact: true })
      void cache.invalidateQueries({ queryKey: appKey(sandboxId) })
      if (mounted.current) onDone(data.pending_release || data.active_release)
    } catch (cause) {
      if (!mounted.current) return
      if (cause instanceof SandboxAppError && (cause.status === 409 || cause.status === 412)) {
        void cache.invalidateQueries({ queryKey: appKey(sandboxId) })
      }
      // Even a rejected fetch can include the request body in its error.
      setError(cause instanceof SandboxAppError || (!action.variables && cause instanceof Error)
        ? cause
        : new Error('Couldn’t confirm the deployment. Check the deployment list before trying again.'))
    } finally {
      inFlight.current = false
      if (mounted.current) setPending(false)
    }
  }
  return {
    isPending,
    error,
    conflict: error instanceof SandboxAppError && (error.status === 409 || error.status === 412),
    reset: () => setError(null),
    submit,
  }
}

export type Actor = { name: string; you: boolean; known: boolean }

/**
 * Who a user id is, for "triggered by". The signed-in person and the
 * workspace's members can be named; any other id (an API key's, a removed
 * member's) is shown as the id it is.
 */
export function useActors(enabled = true): (userId: string | undefined) => Actor | undefined {
  const session = useSession()
  const workspace = useCurrentWorkspace(enabled)
  const members = useWorkspaceMembers(enabled ? workspace.data?.id : undefined)
  const me = session.data?.user?.user
  const list = enabled ? members.data : undefined
  return useMemo(
    () => (userId) => {
      if (!userId) return undefined
      if (me && me.id === userId) return { name: me.name || me.email, you: true, known: true }
      const member = list?.find((item) => item.userId === userId)
      if (member) return { name: member.name || member.email, you: false, known: true }
      return { name: userId, you: false, known: false }
    },
    [me, list],
  )
}

/** The time, refreshed every second while something is counting. */
export function useNow(ticking: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!ticking) return
    setNow(Date.now())
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [ticking])
  return now
}
