import { useCallback, useSyncExternalStore } from 'react'
import {
  useMutation,
  useQuery,
  useQueryClient,
  type QueryClient,
  type UseQueryResult,
} from '@tanstack/react-query'
import { toast } from '@everstack/ui/components'
import { ConnectError } from '@everstack/client'
import {
  listIssues,
  getIssue,
  updateIssueStatus,
  addIssueLabel,
  removeIssueLabel,
  listIssueLabels,
  addIssueComment,
  updateIssueComment,
  deleteIssueComment,
  type IssueLabelParams,
  type ListIssuesParams,
  type UpdateIssueStatusParams,
} from '@/server/issues'
import { cleanWriteError } from '@/components/observability/issues/timeline'
import type { ListIssuesResponse, GetIssueResponse } from '@everstack/proto/everstack/issues/v1/issues_pb'

export const ISSUES_KEY = ['issues'] as const

// A live window gives a new query key every step. Keeping the previous
// rows while the next window loads stops the list from flashing back to a
// skeleton on each step.
/**
 * Everything but the window and the page: placeholder rows are only kept
 * while these stay the same, since under another status, search, sort or
 * filter the previous rows would be wrong.
 */
function listFilterKey(params: ListIssuesParams): string {
  return JSON.stringify([
    params.statusFilter ?? 0,
    params.query ?? '',
    params.sort ?? 0,
    params.categories ?? [],
    params.providers ?? [],
    params.environments ?? [],
    params.assignee ?? '',
    params.onlyNew ?? false,
    params.onlySpiking ?? false,
    params.sdkOnly ?? false,
    params.labels ?? [],
  ])
}

// A live window gives a new query key every step. Keeping the previous
// rows while the next window loads stops the list from flashing back to a
// skeleton on each step.
export function useIssues(
  params: ListIssuesParams,
  options: {
    enabled?: boolean
    refetchInterval?: number
    /**
     * The window as the user chose it (preset or custom range), not its
     * resolved bounds. Previous rows stay up while a live window advances,
     * but not after another range is picked: they would show the old
     * window's counts and changes as if they were the new one's.
     */
    windowKey?: string
  } = {},
): UseQueryResult<ListIssuesResponse, Error> {
  const filterKey = JSON.stringify([listFilterKey(params), options.windowKey ?? ''])
  return useQuery({
    queryKey: [
      ...ISSUES_KEY,
      'list',
      params.from?.toISOString(),
      params.to?.toISOString(),
      filterKey,
      params.limit ?? 100,
      params.offset ?? 0,
    ],
    queryFn: () => listIssues(params),
    placeholderData: (prev, prevQuery) => (prevQuery?.queryKey[4] === filterKey ? prev : undefined),
    refetchOnWindowFocus: false,
    staleTime: 30_000,
    retry: 1,
    enabled: options.enabled,
    refetchInterval: options.refetchInterval,
  })
}

const detailKey = (fingerprint: string) => [...ISSUES_KEY, 'detail', fingerprint] as const

export function useIssue(
  fingerprint: string,
  params: { from?: Date; to?: Date } = {},
): UseQueryResult<GetIssueResponse, Error> {
  return useQuery({
    queryKey: [...detailKey(fingerprint), params.from?.toISOString(), params.to?.toISOString()],
    // The interval is left to the server, which picks it from the window and
    // says which one it used.
    queryFn: () => getIssue(fingerprint, { from: params.from, to: params.to }),
    enabled: !!fingerprint,
    // Only keep the previous window for the same issue.
    placeholderData: (prev, prevQuery) =>
      prevQuery?.queryKey[2] === fingerprint ? prev : undefined,
    refetchOnWindowFocus: false,
    staleTime: 30_000,
    retry: 1,
  })
}

/**
 * The detail the page is currently showing for an issue. The topbar reads
 * this instead of resolving a window of its own: the page owns the clock, and
 * two clocks drift apart and split the cache. Only active (observed) queries
 * count: status depends on the window (regressed means seen after resolving
 * within it), so a cached detail for another window could offer the wrong
 * triage action.
 */
export function useCachedIssue(fingerprint: string): GetIssueResponse | undefined {
  const qc = useQueryClient()
  const cache = qc.getQueryCache()
  const subscribe = useCallback((onChange: () => void) => cache.subscribe(onChange), [cache])
  const read = useCallback(() => {
    let best: { at: number; data: GetIssueResponse } | undefined
    for (const q of cache.findAll({ queryKey: detailKey(fingerprint), type: 'active' })) {
      const data = q.state.data as GetIssueResponse | undefined
      if (data && (!best || q.state.dataUpdatedAt > best.at)) best = { at: q.state.dataUpdatedAt, data }
    }
    return best?.data
  }, [cache, fingerprint])
  return useSyncExternalStore(subscribe, read, read)
}

/**
 * The signed-in user's email (or name) from the cached session, stored with
 * what they write so teammates can read who did it. Read from the cache at
 * write time rather than through useSession, which polls.
 */
export function sessionDisplay(qc: QueryClient): string {
  const data = qc.getQueryData(['auth', 'session']) as { user?: { user?: { email?: string; name?: string } } } | undefined
  return data?.user?.user?.email || data?.user?.user?.name || ''
}

export function useUpdateIssueStatus() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (vars: UpdateIssueStatusParams) => updateIssueStatus({ actorDisplay: sessionDisplay(qc), ...vars }),
    onSuccess: () => {
      // The response is computed over a fixed 7 day window, not the page's,
      // so refetch rather than write it into the cache. Returning the promise
      // keeps the mutation pending until the refetch lands, so the triage
      // buttons cannot offer the old status for a moment and double-send.
      return qc.invalidateQueries({ queryKey: ISSUES_KEY })
    },
    onError: (err: Error) => {
      toast.error(`Could not update the issue: ${err.message}`)
    },
  })
}

/** The server's own message for a refused write, without the code prefix. */
export function writeErrorMessage(err: unknown): string {
  if (err instanceof ConnectError) return cleanWriteError(err.rawMessage)
  return err instanceof Error ? err.message : String(err)
}

const LABELS_KEY = [...ISSUES_KEY, 'labels'] as const

/** The workspace's labels by use, for autocomplete and the label filter. */
export function useIssueLabels(options: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: LABELS_KEY,
    queryFn: () => listIssueLabels(),
    staleTime: 60_000,
    refetchOnWindowFocus: false,
    retry: 1,
    enabled: options.enabled,
  })
}

/**
 * Label add and remove. Each refetches the issue (and lists), since labels
 * show on rows and filter them, and the timeline gains an entry.
 */
export function useIssueLabelMutation(kind: 'add' | 'remove') {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (vars: IssueLabelParams): Promise<string[]> => {
      const withActor = { actorDisplay: sessionDisplay(qc), ...vars }
      return (kind === 'add' ? await addIssueLabel(withActor) : await removeIssueLabel(withActor)).labels
    },
    onSuccess: () => qc.invalidateQueries({ queryKey: ISSUES_KEY }),
    onError: (err: Error) => {
      toast.error(`Could not ${kind === 'add' ? 'add' : 'remove'} the label: ${writeErrorMessage(err)}`)
    },
  })
}

/** Comment writes refetch the issue so the timeline shows the change, or the current state after a refusal. */
function useCommentMutation<V>(fn: (vars: V) => Promise<unknown>, verb: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: fn,
    onSuccess: () => qc.invalidateQueries({ queryKey: [...ISSUES_KEY, 'detail'] }),
    onError: (err: Error) => {
      toast.error(`Could not ${verb} the comment: ${writeErrorMessage(err)}`)
      // A refusal often means the comment changed elsewhere (deleted, for
      // example): show the timeline as it is now.
      void qc.invalidateQueries({ queryKey: [...ISSUES_KEY, 'detail'] })
    },
  })
}

export function useAddIssueComment() {
  const qc = useQueryClient()
  return useCommentMutation(
    (vars: { fingerprint: string; body: string }) => addIssueComment({ ...vars, authorDisplay: sessionDisplay(qc) }),
    'post',
  )
}

export function useUpdateIssueComment() {
  return useCommentMutation(updateIssueComment, 'save')
}

export function useDeleteIssueComment() {
  return useCommentMutation(deleteIssueComment, 'delete')
}
