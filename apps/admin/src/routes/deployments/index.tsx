import { useEffect, useState } from 'react'
import { createFileRoute, Navigate, redirect } from '@tanstack/react-router'
import { DeploymentsLive } from '@/components/deployments-live/deployments-live'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { deploymentsEntryOn } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsNav, useDeploymentsSettled } from '@/lib/hosting-redesign'

/** How long a slow first capability read may hold the page before Studio. */
const SETTLE_WAIT_MS = 2000

export const Route = createFileRoute('/deployments/')({
  // Decide before rendering: off, failed or slow goes to Studio as before.
  // An unknown session leaves the decision to the layout's answer below.
  beforeLoad: async ({ context }) => {
    if (await deploymentsEntryOn(context.queryClient, SETTLE_WAIT_MS) === false) {
      throw redirect({ to: '/deployments/studio', replace: true })
    }
  },
  component: DeploymentsIndex,
})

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
