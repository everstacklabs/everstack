import { createFileRoute, Link, Navigate, redirect } from '@tanstack/react-router'
import { DeploymentsLive } from '@/components/deployments-live/deployments-live'
import { SETTLE_WAIT_MS, Undecided } from '@/components/deployments-live/undecided'
import { deploymentsEntryOn } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsNav, useDeploymentsSettled } from '@/lib/hosting-redesign'

export const Route = createFileRoute('/deployments/')({
  // Decide before rendering: an instance that says off goes to Studio as
  // before. No answer, for any reason, leaves the decision to the page.
  beforeLoad: async ({ context }) => {
    if (await deploymentsEntryOn(context.queryClient, SETTLE_WAIT_MS) === false) {
      throw redirect({ to: '/deployments/studio', replace: true })
    }
  },
  component: DeploymentsIndex,
})

// The entry page where the Deployments capability is confirmed, Studio where
// the gateway says it is off, and neither until it has answered.
function DeploymentsIndex() {
  const on = useDeploymentsNav()
  const settled = useDeploymentsSettled()
  if (on) return <DeploymentsLive />
  if (settled) return <Navigate to="/deployments/studio" replace />
  return <Undecided><Link to="/deployments/studio" className="underline underline-offset-3">Go to Studio</Link></Undecided>
}
