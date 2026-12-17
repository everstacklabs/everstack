import { createFileRoute, Navigate } from '@tanstack/react-router'
import { DeploymentsLive } from '@/components/deployments-live/deployments-live'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { useDeploymentsNav, useDeploymentsSettled } from '@/lib/hosting-redesign'

export const Route = createFileRoute('/deployments/')({
  component: DeploymentsIndex,
})

// The entry page only where the Deployments capability is confirmed. Every
// other instance, and any failed or unknown answer, keeps going to Studio.
function DeploymentsIndex() {
  const on = useDeploymentsNav()
  const settled = useDeploymentsSettled()
  if (on) return <DeploymentsLive />
  if (!settled) return <div className="hosting-page"><HostingSkeleton /></div>
  return <Navigate to="/deployments/studio" replace />
}
