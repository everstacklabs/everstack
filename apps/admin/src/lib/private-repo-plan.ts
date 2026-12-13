/**
 * Whether a plan can deploy from private GitHub repositories. The gateway
 * decides (`sandbox_private_repo_deploy` in pkg/plans/plans.json, checked
 * before every authenticated fetch); this reads the same file so a form can
 * say so before the request is refused.
 *
 * The gateway asks for the plan whenever a clone carries a GitHub
 * installation, public repository or not. So a plan without the feature
 * must clone without one, which only reaches public repositories.
 */
import plansConfig from '../../../../pkg/plans/plans.json'

export const PRIVATE_REPO_FEATURE = 'sandbox_private_repo_deploy'

type PlanEntry = { name?: string; features?: { name: string; enabled: boolean }[] }
const plans = (plansConfig as { plans?: Record<string, PlanEntry> }).plans ?? {}

/** The plan tier ("free", "basic", "pro", "enterprise") includes private repositories. */
export function planAllowsPrivateRepos(tier: string | undefined): boolean {
  const plan = plans[(tier ?? '').toLowerCase()]
  return plan?.features?.some((feature) => feature.name === PRIVATE_REPO_FEATURE && feature.enabled) ?? false
}

/** The cheapest plan that includes private repositories, by its public name ("Build"). */
export function privateRepoPlanName(): string {
  for (const tier of ['free', 'basic', 'pro', 'enterprise']) {
    if (planAllowsPrivateRepos(tier)) return plans[tier]?.name ?? tier
  }
  return 'a paid'
}

/**
 * The installation to send with a clone. A typed address is always cloned
 * without one. A picked repository carries its installation only when the
 * plan includes private repositories; otherwise it is cloned as the public
 * repository it must be.
 */
export function cloneInstallationId(installationId: number, privateAllowed: boolean): number {
  return privateAllowed && installationId > 0 ? installationId : 0
}
