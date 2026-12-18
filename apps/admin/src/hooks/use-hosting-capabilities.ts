import { createContext, useContext, useLayoutEffect, useState, useSyncExternalStore, type Dispatch, type SetStateAction } from 'react'
import { queryOptions, useQuery } from '@tanstack/react-query'
import { getActiveOrgId, subscribeActiveOrg } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { getSession } from '@/server/auth'
import { projectCapabilities, type ProjectCapabilities } from '@/server/hosting-policy'
import { useSession } from './auth/use-auth'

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
 * The redesign and the Deployments nav, each only when confirmed for this
 * identity. `settled` is false until the first read after mount finishes,
 * so a page can wait instead of acting on an unknown answer; `answered` is
 * true only when the newest read succeeded, so a failure is never remembered.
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
  const [confirmed, setConfirmed] = useState<{ scope: string; deployments: boolean; personal: boolean }>()
  const listed = current && caps.isFetchedAfterMount && caps.data?.redesign === true
  const deployments = listed && caps.data?.feature?.('deployments_nav') === true
  const personal = deployments && caps.data?.feature?.('deployments_personal') === true
  useLayoutEffect(() => {
    if (!caps.isFetchedAfterMount || caps.isSuccess) setConfirmed(listed ? { scope, deployments, personal } : undefined)
  }, [scope, listed, deployments, personal, caps.isFetchedAfterMount, caps.isSuccess])
  const kept = confirmed?.scope === scope
  const redesign = listed && (caps.isSuccess || kept)
  const nav = redesign && (caps.isSuccess ? deployments : kept && confirmed.deployments)
  return {
    redesign,
    deployments: nav,
    personal: nav && (caps.isSuccess ? personal : kept && confirmed.personal),
    settled: !current || caps.isFetchedAfterMount,
    answered: current && caps.isFetchedAfterMount && caps.isSuccess,
  }
}
