import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsNav } from '@/lib/hosting-redesign'
import { deploymentsNavCounts, deploymentsOverview, recordDeploymentsVisit } from '@/server/hosting-deployments'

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
 * The entry page: record this visit once per mount, then read the cards.
 * The overview reads the visit before this one and never moves it.
 */
export function useDeploymentsEntry() {
  const identity = useHostingIdentity()
  const [mount] = useState(() => Math.random().toString(36).slice(2))
  const ready = !!identity?.[2]
  const visit = useQuery({
    queryKey: ['deployments-visit', ...(identity ?? []), mount],
    queryFn: ({ signal }) => recordDeploymentsVisit(signal),
    enabled: ready,
    staleTime: Infinity,
    gcTime: 0,
    retry: 1,
  })
  const overview = useQuery({
    queryKey: ['deployments-overview', ...(identity ?? [])],
    queryFn: ({ signal }) => deploymentsOverview(signal),
    // A failed visit write still shows the page; it only loses "New".
    enabled: ready && (visit.isSuccess || visit.isError),
    staleTime: 15_000,
    refetchInterval: 60_000,
    retry: 1,
  })
  return overview
}
