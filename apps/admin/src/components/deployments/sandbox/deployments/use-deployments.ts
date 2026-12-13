/**
 * A sandbox's application and its deployments, read from the gateway. One
 * query holds every loaded page of history; its first page is the
 * application itself (state, URL, health, replicas) and is refetched while
 * a deployment is running.
 */
import { useEffect, useMemo, useState } from 'react'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCurrentWorkspace, useSession, useWorkspaceMembers } from '@/hooks/auth'
import { sandboxApp, sandboxAppCapabilities, type AppAction } from '@/server/sandbox-app'
import { mergeHistory } from './release-model'

const PAGE_SIZE = 25

const appKey = (sandboxId: string) => ['sandbox-app', sandboxId] as const
const deploymentsKey = (sandboxId: string) => [...appKey(sandboxId), 'deployments'] as const

/** What this gateway and plan can do for the sandbox's deployments. */
export function useDeployCapabilities(sandboxId: string) {
  return useQuery({
    queryKey: ['sandbox-app-capability', sandboxId],
    queryFn: ({ signal }) => sandboxAppCapabilities(sandboxId, signal),
    staleTime: 60_000,
    retry: false,
  })
}

export function useDeployments(sandboxId: string) {
  const query = useInfiniteQuery({
    queryKey: deploymentsKey(sandboxId),
    queryFn: ({ pageParam, signal }) =>
      sandboxApp(sandboxId, undefined, signal, { cursor: pageParam || undefined, limit: PAGE_SIZE }),
    initialPageParam: '',
    getNextPageParam: (last) => last.next_cursor || undefined,
    retry: false,
    refetchInterval: (q) => {
      const first = q.state.data?.pages[0]
      return first?.pending_release ? 2500 : first?.published ? 15_000 : false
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
 * One deployment by id. The gateway has no read for a single release, so
 * older pages are walked until it turns up or history runs out.
 */
export function useDeployment(sandboxId: string, releaseId: string) {
  const deployments = useDeployments(sandboxId)
  const { releases, hasOlder, isLoadingOlder, loadOlder, error } = deployments
  const release = releases.find((item) => item.id === releaseId)
  useEffect(() => {
    if (!release && hasOlder && !isLoadingOlder && !error) loadOlder()
  }, [release, hasOlder, isLoadingOlder, error, loadOlder])
  return {
    ...deployments,
    release,
    /**
     * Still looking: the first page is loading or was read before this page
     * opened (a deployment started since would not be in it), or older pages
     * are being walked.
     */
    searching: !release && !error && (deployments.isLoading || !deployments.isFresh || !!hasOlder),
  }
}

/** Deploy, roll back, change the custom domain or unpublish. */
export function useDeploymentAction(sandboxId: string) {
  const cache = useQueryClient()
  return useMutation({
    mutationFn: (action: AppAction) => sandboxApp(sandboxId, action),
    onSuccess: () => cache.invalidateQueries({ queryKey: appKey(sandboxId) }),
  })
}

export type Actor = { name: string; you: boolean; known: boolean }

/**
 * Who a user id is, for "triggered by". The signed-in person and the
 * workspace's members can be named; any other id (an API key's, a removed
 * member's) is shown as the id it is.
 */
export function useActors(): (userId: string | undefined) => Actor | undefined {
  const session = useSession()
  const members = useWorkspaceMembers(workspace.data?.id)
  const me = session.data?.user?.user
  const list = members.data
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
