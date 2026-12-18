import { useEffect, useState } from 'react'
import { createFileRoute, Link, Navigate, redirect } from '@tanstack/react-router'
import { DeploymentsLive } from '@/components/deployments-live/deployments-live'
import { SETTLE_WAIT_MS, Undecided } from '@/components/deployments-live/undecided'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { useDeploymentsAwaited } from '@/hooks/use-deployments-awaited'
import { heldDeploymentsNav } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsNav, useDeploymentsSettled } from '@/lib/hosting-redesign'

export const Route = createFileRoute('/deployments/')({
  // An answer the layout already holds saves a frame of the skeleton. It
  // never reads or waits: without an answer the page decides.
  beforeLoad: ({ context }) => {
    if (heldDeploymentsNav(context.queryClient) === false) {
      throw redirect({ to: '/deployments/studio', replace: true })
    }
  },
  component: DeploymentsIndex,
})

// The entry page only where the Deployments capability is confirmed. Every
// other instance, and any failed, unknown or slow answer, keeps going to
// Studio, except for a person known to have the page: they are told it is
// waiting.
function DeploymentsIndex() {
  const on = useDeploymentsNav()
  const settled = useDeploymentsSettled()
  const awaited = useDeploymentsAwaited()
  const [waited, setWaited] = useState(false)
  useEffect(() => {
    if (settled) return
    const timer = setTimeout(() => setWaited(true), SETTLE_WAIT_MS)
    return () => clearTimeout(timer)
  }, [settled])
  if (on) return <DeploymentsLive />
  if (awaited) return <Undecided><Link to="/deployments/studio" className="underline underline-offset-3">Go to Studio</Link></Undecided>
  if (!settled && !waited) return <div className="hosting-page"><HostingSkeleton /></div>
  return <Navigate to="/deployments/studio" replace />
}
