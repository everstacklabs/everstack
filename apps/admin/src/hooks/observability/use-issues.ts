import {
  useIsMutating,
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from '@tanstack/react-query'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { toast } from '@everstack/ui/components'
import { ConnectError } from '@everstack/client'
import {
  listIssues,
  getIssue,
  explainIssue,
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
import type { Diagnosis, ListIssuesResponse, GetIssueResponse } from '@everstack/proto/everstack/issues/v1/issues_pb'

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
  const filterKey = JSON.stringify([getApiBaseUrl(), getActiveOrgId(), listFilterKey(params), options.windowKey ?? ''])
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
    queryFn: ({ signal }) => listIssues(params, signal),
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

export function useUpdateIssueStatus() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (vars: UpdateIssueStatusParams) => updateIssueStatus(vars),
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

// AI explanations live outside ISSUES_KEY on purpose: every triage change,
// label and Refresh invalidates that prefix, and an explanation is neither
// refetched nor thrown away by those. It is kept for the session, so closing
// an issue and opening it again shows the explanation without a second call.
const explainKey = (fingerprint: string) => ['issue-explanation', fingerprint] as const

/** The AI explanation already fetched for an issue this session, if any. */
export function useIssueExplanation(fingerprint: string): Diagnosis | undefined {
  const { data } = useQuery<Diagnosis | null>({
    queryKey: explainKey(fingerprint),
    // Never fetched on its own: it spends the customer's tokens, so only the
    // mutation below fills it.
    queryFn: () => null,
    enabled: false,
    staleTime: Infinity,
    gcTime: Infinity,
  })
  return data ?? undefined
}

/**
 * "Explain with AI" for one issue. A click runs it; nothing else does. The
 * result is cached per fingerprint (see useIssueExplanation). Errors are not
 * toasted: the caller shows `error` inline with writeErrorMessage. `isPending`
 * follows the request across a remount, so leaving the issue and coming back
 * mid-request does not offer the button again.
 */
export function useExplainIssue(fingerprint: string) {
  const qc = useQueryClient()
  const mutationKey = explainKey(fingerprint)
  const mutation = useMutation({
    mutationKey,
    mutationFn: async (vars: { from?: Date; to?: Date }) => {
      const diagnosis = await explainIssue(fingerprint, vars)
      if (!diagnosis) throw new Error('No explanation came back. Try again.')
      return diagnosis
    },
    onSuccess: (diagnosis) => {
      qc.setQueryData<Diagnosis | null>(explainKey(fingerprint), diagnosis)
    },
  })
  const running = useIsMutating({ mutationKey }) > 0
  return { explain: mutation.mutate, isPending: running, error: mutation.error, reset: mutation.reset }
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
    mutationFn: async (vars: IssueLabelParams): Promise<string[]> =>
      (kind === 'add' ? await addIssueLabel(vars) : await removeIssueLabel(vars)).labels,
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
  return useCommentMutation(addIssueComment, 'post')
}

export function useUpdateIssueComment() {
  return useCommentMutation(updateIssueComment, 'save')
}

export function useDeleteIssueComment() {
  return useCommentMutation(deleteIssueComment, 'delete')
}
