import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { useEffect, useMemo } from 'react'
import { useDeploymentsNav, useDeploymentsSettled, useHostingRedesign } from '@/lib/hosting-redesign'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useDisplayedPathname } from './use-displayed-pathname'
import { useQueryClient } from '@tanstack/react-query'
import { useFeatureSet } from '@/hooks/use-features'
import { featureBlocked, isEvaluationFeature } from '@/hooks/ee/feature-access'
import { FeatureKey } from '@/config/features'
import { usePermissions } from '@/hooks/auth'
import { canViewPath, useMyAccess, type MyAccess } from '@/hooks/auth/use-my-access'
import {
  licenseKeys,
  useIsCommunityEdition,
  useLicenseStatus,
} from '@/hooks/license/use-license-status'
import {
  activePage,
  activeTab,
  agentInPath,
  sandboxInPath,
  buildProducts,
  holdFrom,
  isStudioEditor,
  rememberedSlot,
  slotValue,
  type NavSlot,
  productForPath,
  type Product,
} from './products'

/**
 * The tier chip for a gated page: the tier it needs on Community Edition or
 * below it, EE when it is on but Enterprise adds more, nothing on Enterprise
 * or a development build. Same rules as the sidebar this replaces.
 */
function useTierBadge() {
  const featureSet = useFeatureSet()
  const isCE = useIsCommunityEdition()
  const { data: licenseStatus } = useLicenseStatus()
  const tier = licenseStatus?.license?.tier?.toLowerCase() ?? 'free'
  const isDev = licenseStatus?.gateway?.edition === 'dev'
  return useMemo(
    () =>
      (
        featureKey: (typeof FeatureKey)[keyof typeof FeatureKey],
        requiredTier: string,
      ) => {
        if (isDev) return undefined
        if (featureBlocked(featureKey, !!featureSet?.has(featureKey), isCE, isDev)) return requiredTier
        if (isEvaluationFeature(featureKey)) return undefined
        if (tier !== 'enterprise') return 'EE'
        return undefined
      },
    [featureSet, isCE, tier, isDev],
  )
}

/** Picks up a plan change made in another tab (the Stripe checkout flow). */
function useLicenseRefresh() {
  const queryClient = useQueryClient()
  useEffect(() => {
    const invalidate = () => {
      queryClient.invalidateQueries({ queryKey: licenseKeys.status() })
    }
    const handleStorage = (e: StorageEvent) => {
      if (e.key === 'evs:license-changed') invalidate()
    }
    window.addEventListener('focus', invalidate)
    window.addEventListener('storage', handleStorage)
    window.addEventListener('evs:license-changed', invalidate)
    return () => {
      window.removeEventListener('focus', invalidate)
      window.removeEventListener('storage', handleStorage)
      window.removeEventListener('evs:license-changed', invalidate)
    }
  }, [queryClient])
}

/**
 * Drops the pages a role cannot view, and products left with none, once the
 * instance enforces role permissions. Until then everything shows.
 */
function hideUnviewable<T extends { products: Product[]; settings: Product }>(
  access: MyAccess | undefined,
  nav: T,
  deployments = false,
): T {
  if (!access?.enforced) return nav
  const keep = (p: Product): Product => ({
    ...p,
    pages: p.pages.filter((page) => canViewPath(access, page.href, deployments)),
  })
  return {
    ...nav,
    products: nav.products.map(keep).filter((p) => p.pages.length > 0),
    settings: keep(nav.settings),
  }
}

/**
 * What fills the products' swap slot, for drawing the product list. Until
 * this mount's first capability read finishes, the answer this browser last
 * confirmed for the same person stands in, so the list does not swap its
 * rows (and move every row under them) on each load. Only the drawing uses
 * it: the routes still wait for the confirmed answer. undefined means this
 * browser has never had an answer for the person: the rows that depend on
 * it are held until the read finishes (the very first load).
 */
function useSteadySlot(): NavSlot | undefined {
  const on = useDeploymentsNav()
  const redesign = useHostingRedesign()
  const settled = useDeploymentsSettled()
  const identity = useHostingIdentity()
  const key = identity?.[2] ? 'deployments-nav-seen:' + JSON.stringify(identity) : ''
  const answer: NavSlot = on ? 'deployments' : redesign ? 'hosting' : 'none'
  const remembered = useMemo(() => {
    try {
      return rememberedSlot(key ? localStorage.getItem(key) : '0')
    } catch {
      // Without storage nothing is ever remembered: draw master's list.
      return 'none' as const
    }
  }, [key])
  useEffect(() => {
    if (!settled || !key) return
    try {
      localStorage.setItem(key, slotValue(answer))
    } catch {
      /* Browsers can disable site storage. */
    }
  }, [settled, answer, key])
  return settled ? answer : remembered
}

/** Products, the one open, its tab, and the page kinds the shell treats differently. */
export function useConsoleNav() {
  useLicenseRefresh()
  const pathname = useDisplayedPathname()
  const featureSet = useFeatureSet()
  const { can } = usePermissions()
  const badge = useTierBadge()
  const canManageBilling = can('org:manage_billing')

  const { data: access } = useMyAccess()
  const slot = useSteadySlot()
  const deploymentsNav = slot === 'deployments'
  // Not known yet: draw the longest list, whose rows from the slot on are
  // held, so the hold is never shorter than what replaces it.
  const hostingRedesign = slot !== 'none'
  const { products, settings } = useMemo(
    () =>
      hideUnviewable(access, buildProducts({
        hostingRedesign,
        deploymentsNav,
        guardrails: !!featureSet?.has(FeatureKey.GUARDRAILS),
        customDomain: !!featureSet?.has(FeatureKey.CUSTOM_DOMAIN),
        catalog: !!featureSet?.has(FeatureKey.AI_GATEWAY_SETTINGS),
        canManageBilling,
        cloudBillingUrl: isCloudManaged() ? getCloudBillingUrl() : undefined,
        badges: {
          metrics: badge(FeatureKey.ADVANCED_ANALYTICS, 'Pro'),
          alerts: undefined,
          evaluations: badge(FeatureKey.EVALUATIONS, 'Pro'),
          prompts: badge(FeatureKey.PROMPT_MANAGEMENT, 'Pro'),
          voice: badge(FeatureKey.VOICE, 'Pro'),
          sshKeys: badge(FeatureKey.SANDBOX_SSH, 'Pro'),
          team: badge(FeatureKey.TEAM_MANAGEMENT, 'Basic'),
          auditLogs: badge(FeatureKey.AUDIT_LOGS, 'Pro'),
        },
      }), deploymentsNav),
    [featureSet, canManageBilling, badge, access, hostingRedesign, deploymentsNav],
  )

  const all = useMemo(() => [...products, settings], [products, settings])
  const current = productForPath(all, pathname)
  const page = activePage(current, pathname)
  return {
    pathname,
    products,
    /** Index of the first held product, while the nav is not yet known. */
    hold: holdFrom(products, slot),
    /** Pinned and Recent belong under the products drawn (the steady nav). */
    places: slot === 'deployments',
    settings,
    current,
    page,
    tab: activeTab(current, pathname),
    agentId: agentInPath(pathname),
    sandboxId: sandboxInPath(pathname),
    studioEditor: isStudioEditor(pathname),
    inChat: pathname === '/chat' || pathname.startsWith('/chat/'),
    isHome: pathname === '/',
  }
}

export type ConsoleNav = ReturnType<typeof useConsoleNav>
