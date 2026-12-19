import { useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { rereadSession, useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsNav } from '@/lib/hosting-redesign'
import { deploymentsNavCounts, deploymentsOverview, OtherPersonError, recordDeploymentsVisit, type DeploymentsRange } from '@/server/hosting-deployments'

/** Sidebar and tab counts. Only read where the Deployments nav is on. */
export function useDeploymentsNavCounts() {
  const on = useDeploymentsNav()
  const identity = useHostingIdentity()
  return useQuery({
    queryKey: ['deployments-nav', ...(identity ?? [])],
    queryFn: ({ signal }) => deploymentsNavCounts(signal),
    enabled: on && !!identity?.[2],
    staleTime: 30_000,
    refetchInterval: 60_000,
    retry: false,
  })
}

/**
 * The entry page: record this visit once per mount, then read the cards
 * for the chosen range. The overview reads the visit before this one and
 * never moves it; changing the range reads again without a new visit.
 */
export function useDeploymentsEntry(range: DeploymentsRange) {
  const identity = useHostingIdentity()
  const [mount] = useState(() => Math.random().toString(36).slice(2))
  const ready = !!identity?.[2]
  const visit = useQuery({
    queryKey: ['deployments-visit', ...(identity ?? []), mount],
    queryFn: async ({ signal, client }) => {
      try {
        return await recordDeploymentsVisit(signal, identity![2]!)
      } catch (error) {
        if (error instanceof OtherPersonError) rereadSession(client)
        throw error
      }
    },
    enabled: ready,
    staleTime: Infinity,
    gcTime: 0,
    retry: (failures, error) => failures < 1 && !(error instanceof OtherPersonError),
  })
  const overview = useQuery({
    queryKey: ['deployments-overview', ...(identity ?? []), range],
    queryFn: ({ signal }) => deploymentsOverview(signal, range),
    // Keep the cards on screen while another range loads.
    placeholderData: keepPreviousData,
    // A failed visit write still shows the page; it only loses "New".
    enabled: ready && (visit.isSuccess || visit.isError),
    staleTime: 15_000,
    refetchInterval: 60_000,
    retry: 1,
  })
  return overview
}
