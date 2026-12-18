import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { planAllowsPrivateRepos, privateRepoPlanName } from '@/lib/private-repo-plan'

export type PrivateRepoAccess = {
  /** The plan includes private repositories. True until the plan is known, so nothing flickers shut. */
  allowed: boolean
  /** A few words for a locked row: "Build plan". */
  hint: string
  /** Where the plan is changed. */
  upgradeUrl: string
}

/**
 * Whether this instance's plan can deploy from private GitHub repositories,
 * for forms that are not about one sandbox. A sandbox's Deployments pages
 * ask the gateway instead (`private_repo_deploy` in its capabilities).
 */
export function usePrivateRepos(): PrivateRepoAccess {
  const { data } = useLicenseStatus()
  const known = !!data
  const dev = data?.gateway?.edition === 'dev'
  return {
    allowed: !known || dev || planAllowsPrivateRepos(data?.license?.tier),
    hint: `${privateRepoPlanName()} plan`,
    upgradeUrl: isCloudManaged() ? getCloudBillingUrl() : '/settings/billing',
  }
}
