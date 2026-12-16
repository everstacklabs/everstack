import { createContext, useContext, useLayoutEffect, useState, useSyncExternalStore, type Dispatch, type SetStateAction } from 'react'
import { queryOptions, useQuery } from '@tanstack/react-query'
import { getActiveOrgId, subscribeActiveOrg } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { projectCapabilities, type ProjectCapabilities } from '@/server/hosting-policy'
import { useSession } from './auth/use-auth'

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
  const [confirmed, setConfirmed] = useState<string>()
  const listed = current && caps.isFetchedAfterMount && caps.data?.redesign === true
  useLayoutEffect(() => {
    if (!caps.isFetchedAfterMount || caps.isSuccess) setConfirmed(listed ? scope : undefined)
  }, [scope, listed, caps.isFetchedAfterMount, caps.isSuccess])
  return listed && (caps.isSuccess || confirmed === scope)
}
