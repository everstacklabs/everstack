import { useEffect, useState } from 'react'
import { createFileRoute, Navigate } from '@tanstack/react-router'
import { DeploymentsLive } from '@/components/deployments-live/deployments-live'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { useDeploymentsNav, useDeploymentsSettled } from '@/lib/hosting-redesign'

export const Route = createFileRoute('/deployments/')({
  component: DeploymentsIndex,
})

/** How long a slow first capability read may hold the page before Studio. */
const SETTLE_WAIT_MS = 2000

// The entry page only where the Deployments capability is confirmed. Every
// other instance, and any failed, unknown or slow answer, keeps going to
// Studio.
function DeploymentsIndex() {
  const on = useDeploymentsNav()
  const settled = useDeploymentsSettled()
  const [waited, setWaited] = useState(false)
  useEffect(() => {
    if (settled) return
    const timer = setTimeout(() => setWaited(true), SETTLE_WAIT_MS)
    return () => clearTimeout(timer)
  }, [settled])
  if (on) return <DeploymentsLive />
  if (!settled && !waited) return <div className="hosting-page"><HostingSkeleton /></div>
  return <Navigate to="/deployments/studio" replace />
}
