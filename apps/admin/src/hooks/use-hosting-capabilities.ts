import { useSyncExternalStore } from 'react'
import { queryOptions, useQuery } from '@tanstack/react-query'
import { getActiveOrgId, subscribeActiveOrg } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { projectCapabilities } from '@/server/hosting-policy'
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
    queryFn: ({ signal }) => projectCapabilities(signal),
    retry: false,
    gcTime: 0,
    staleTime: 15_000,
  })
}

export function useHostingRollout(key: ReturnType<typeof useHostingIdentity>) {
  const current = !!key?.[2]
  const caps = useQuery({
    ...hostingCapabilitiesQuery(key),
    enabled: current,
    refetchOnMount: 'always',
    refetchInterval: 30_000,
  })
  // An earlier success can remain in the query cache after a failed refresh.
  return current && caps.isSuccess && caps.isFetchedAfterMount && caps.data.redesign
}
