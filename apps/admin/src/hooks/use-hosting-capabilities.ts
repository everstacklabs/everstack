import { createContext, useContext, useLayoutEffect, useState, useSyncExternalStore, type Dispatch, type SetStateAction } from 'react'
import { queryOptions, useQuery, type QueryClient } from '@tanstack/react-query'
import { getActiveOrgId, subscribeActiveOrg } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { projectCapabilities, type ProjectCapabilities } from '@/server/hosting-policy'
import { useSession, type SessionResponse } from './auth/use-auth'

export function useHostingIdentity() {
  const { data } = useSession()
  const org = useSyncExternalStore(subscribeActiveOrg, getActiveOrgId)
  // The session can change a render before its transport interceptor.
  if ((data?.user?.organizations?.[0]?.id || null) !== org) return null
  return [getApiBaseUrl(), org, data?.user?.user?.id] as const
}

export function hostingCapabilitiesQuery(key: ReturnType<typeof useHostingIdentity>) {
  return queryOptions({
    queryKey: ['hosting-capabilities', ...(key ?? [])],
    queryFn: ({ signal, client, queryKey }) =>
      projectCapabilities(signal, client.getQueryData<ProjectCapabilities>(queryKey)?.redesign === true),
    retry: false,
    gcTime: 0,
    staleTime: 15_000,
  })
}

/**
 * Whether /deployments shows the entry page, decided before it renders.
 * False only when the gateway answered that it does not. A failed or slow
 * read (over `wait` ms) decides nothing: an answer already confirmed for
 * this person stands, and otherwise `undefined` leaves the page to wait for
 * the layout's own read.
 */
export async function deploymentsEntryOn(client: QueryClient, wait = 2000): Promise<boolean | undefined> {
  const session = client.getQueryData<SessionResponse>(['auth', 'session'])
  const user = session?.user?.user?.id
  if (!session || !user) return undefined
  const org = getActiveOrgId()
  if ((session.user?.organizations?.[0]?.id || null) !== org) return undefined
  const query = hostingCapabilitiesQuery([getApiBaseUrl(), org, user] as const)
  const shown = (caps?: ProjectCapabilities) => !!caps?.redesign && caps.feature?.('deployments_nav') === true
  // The layout holds this answer and keeps reading it, so a click never waits.
  if (shown(client.getQueryData(query.queryKey))) return true
  let timer: ReturnType<typeof setTimeout> | undefined
  const slow = new Promise<undefined>((resolve) => { timer = setTimeout(resolve, wait, undefined) })
  try {
    const caps = await Promise.race([client.fetchQuery(query), slow])
    return caps && shown(caps)
  } catch {
    return undefined
  } finally {
    clearTimeout(timer)
  }
}

// Count only mounted writes in this console. No request payloads or secrets
// need to go into the mutation cache just to pause a background poll.
export const HostingWrites = createContext<Dispatch<SetStateAction<number>> | null>(null)

export function useTrackHostingWrite(busy: boolean) {
  const update = useContext(HostingWrites)
  useLayoutEffect(() => {
    if (!busy || !update) return
    update((count) => count + 1)
    return () => update((count) => count - 1)
  }, [busy, update])
}

export function useHostingRollout(key: ReturnType<typeof useHostingIdentity>, writing = false) {
  return useHostingRolloutFlags(key, writing).redesign
}

/**
 * The redesign, the Deployments nav and its project and thing pages, each
 * only when confirmed for this identity. `settled` is false until the gateway
 * has answered once since mount, on or off: a failed read is no answer, so a
 * page waits instead of acting on one.
 */
export function useHostingRolloutFlags(key: ReturnType<typeof useHostingIdentity>, writing = false) {
  const current = !!key?.[2]
  const caps = useQuery({
    ...hostingCapabilitiesQuery(key),
    enabled: current,
    refetchOnMount: 'always',
    refetchInterval: writing ? false : 30_000,
  })
  // TanStack keeps data after a failed refresh, including on a new mount
  // with a warm cache. Only trust a decision confirmed here for this identity.
  const scope = JSON.stringify(key)
  const [confirmed, setConfirmed] = useState<{ scope: string; deployments: boolean; pages: boolean }>()
  const listed = current && caps.isFetchedAfterMount && caps.data?.redesign === true
  const deployments = listed && caps.data?.feature?.('deployments_nav') === true
  // The pages hang off the nav: never on without it.
  const pages = deployments && caps.data?.feature?.('deployments_pages') === true
  useLayoutEffect(() => {
    if (!caps.isFetchedAfterMount || caps.isSuccess) setConfirmed(listed ? { scope, deployments, pages } : undefined)
  }, [scope, listed, deployments, pages, caps.isFetchedAfterMount, caps.isSuccess])
  const [answered, setAnswered] = useState<string>()
  const answer = current && caps.isFetchedAfterMount && caps.isSuccess
  useLayoutEffect(() => {
    if (answer) setAnswered(scope)
  }, [answer, scope])
  const kept = confirmed?.scope === scope
  const redesign = listed && (caps.isSuccess || kept)
  const nav = redesign && (caps.isSuccess ? deployments : kept && confirmed.deployments)
  return {
    redesign,
    deployments: nav,
    pages: nav && (caps.isSuccess ? pages : kept && confirmed.pages),
    settled: !current || answer || answered === scope,
  }
}
