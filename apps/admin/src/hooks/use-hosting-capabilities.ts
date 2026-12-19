import { createContext, useContext, useLayoutEffect, useState, useSyncExternalStore, type Dispatch, type SetStateAction } from 'react'
import { queryOptions, useQuery, type QueryClient } from '@tanstack/react-query'
import { getActiveOrgId, subscribeActiveOrg } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { getSession } from '@/server/auth'
import { projectCapabilities, type ProjectCapabilities } from '@/server/hosting-policy'
import { useSession, type SessionResponse } from './auth/use-auth'

export function useHostingIdentity() {
  const { data } = useSession()
  const org = useSyncExternalStore(subscribeActiveOrg, getActiveOrgId)
  // The session can change a render before its transport interceptor.
  if ((data?.user?.organizations?.[0]?.id || null) !== org) return null
  return [getApiBaseUrl(), org, data?.user?.user?.id] as const
}

/**
 * Whether a request sent now is still made as key: the browser's session is
 * asked again, because another tab can sign in as someone else while this
 * page keeps the person it last read. Throws when the session cannot be read.
 */
export async function isHostingIdentity(key: readonly unknown[]): Promise<boolean> {
  const { authenticated, user } = await getSession()
  return !!authenticated && !!key[2] && user?.user?.id === key[2] &&
    (user?.organizations?.[0]?.id || null) === key[1] && getActiveOrgId() === key[1] && getApiBaseUrl() === key[0]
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

export const navOn = (caps: ProjectCapabilities) => caps.redesign && caps.feature?.('deployments_nav') === true

/**
 * The Deployments nav as the layout last read it for this person: undefined
 * without an answer. Only the cache is asked, so nothing ever waits on it.
 */
export function heldDeploymentsNav(client: QueryClient): boolean | undefined {
  const session = client.getQueryData<SessionResponse>(['auth', 'session'])
  const user = session?.user?.user?.id
  const org = getActiveOrgId()
  if (!user || (session.user?.organizations?.[0]?.id || null) !== org) return undefined
  const caps = client.getQueryData(hostingCapabilitiesQuery([getApiBaseUrl(), org, user]).queryKey)
  return caps && navOn(caps)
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
 * The redesign, the Deployments nav, its project and thing pages and server
 * Pinned and Recent, each only when confirmed for this identity. `settled`
 * is false until the first read after mount finishes, so a page can wait
 * instead of acting on an unknown answer; `answered` is true only when the
 * newest read succeeded, so a failure is never remembered.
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
  const [confirmed, setConfirmed] = useState<{ scope: string; deployments: boolean; pages: boolean; personal: boolean }>()
  const listed = current && caps.isFetchedAfterMount && caps.data?.redesign === true
  const deployments = listed && caps.data?.feature?.('deployments_nav') === true
  // Both hang off the nav, never on without it, and neither needs the other.
  const pages = deployments && caps.data?.feature?.('deployments_pages') === true
  const personal = deployments && caps.data?.feature?.('deployments_personal') === true
  useLayoutEffect(() => {
    if (!caps.isFetchedAfterMount || caps.isSuccess) setConfirmed(listed ? { scope, deployments, pages, personal } : undefined)
  }, [scope, listed, deployments, pages, personal, caps.isFetchedAfterMount, caps.isSuccess])
  const kept = confirmed?.scope === scope
  const redesign = listed && (caps.isSuccess || kept)
  const nav = redesign && (caps.isSuccess ? deployments : kept && confirmed.deployments)
  return {
    redesign,
    deployments: nav,
    pages: nav && (caps.isSuccess ? pages : kept && confirmed.pages),
    personal: nav && (caps.isSuccess ? personal : kept && confirmed.personal),
    settled: !current || caps.isFetchedAfterMount,
    answered: current && caps.isFetchedAfterMount && caps.isSuccess,
  }
}
