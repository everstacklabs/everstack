/**
 * Whether this browser last confirmed the Deployments nav for one person:
 * this gateway, organization and user, and nobody else. The one place that
 * names the marker.
 */
type Identity = readonly [string, string | null, string | undefined] | null

export function deploymentsSeenKey(identity: Identity) {
  return identity?.[2] ? 'deployments-nav-seen:' + JSON.stringify(identity) : ''
}

export function deploymentsSeen(key: string) {
  try {
    return key ? localStorage.getItem(key) === '1' : false
  } catch {
    /* Browsers can disable site storage. */
    return false
  }
}
