import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { isCloudManaged } from '@/lib/cloud-mode'
import { isBilledTier } from './sandbox-model'

/**
 * Whether cost figures and billing sentences apply here: a managed cloud
 * tenant on a list-priced plan. False while the plan is still loading, so a
 * figure never flashes on a self-hosted or contract account.
 */
export function useSandboxBilled(): boolean {
  const { data } = useLicenseStatus()
  return isBilledTier(isCloudManaged(), data?.license?.tier)
}
