import { useQueryClient } from '@tanstack/react-query'
import { deploymentsSeen, deploymentsSeenKey } from '@/lib/deployments-seen'
import { useDeploymentsAnswered, useDeploymentsNav } from '@/lib/hosting-redesign'
import { hostingCapabilitiesQuery, navOn, useHostingIdentity } from './use-hosting-capabilities'

/** What the gateway last said to this person in this console, however old. */
function useHeld() {
  const client = useQueryClient()
  const identity = useHostingIdentity()
  return { identity, caps: client.getQueryData(hostingCapabilitiesQuery(identity).queryKey) }
}

/**
 * No answer now, for a person the gateway is known to have said "on" to: the
 * answer still held or, without one, the marker this browser keeps. A page
 * may then say it is waiting. Everyone else gets what an instance without
 * Deployments always got.
 */
export function useDeploymentsAwaited() {
  const on = useDeploymentsNav()
  const answered = useDeploymentsAnswered()
  const { identity, caps } = useHeld()
  if (on || answered || !identity?.[2]) return false
  return caps ? navOn(caps) : deploymentsSeen(deploymentsSeenKey(identity))
}

/**
 * The same for the project and thing pages. No older console has them, so
 * anyone may wait, unless the last answer already said they are off.
 */
export function useDeploymentsPagesAwaited() {
  const answered = useDeploymentsAnswered()
  const { identity, caps } = useHeld()
  if (answered || !identity?.[2]) return false
  return !caps || (navOn(caps) && caps.feature?.('deployments_pages') === true)
}
