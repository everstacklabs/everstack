import { motion } from 'framer-motion'
import { Icon } from '@iconify/react'
import { cn } from '@everstack/utils/functions/cn'
import { ui } from '@everstack/ui'
import type { Plan, BillingPeriod } from '../../lib/plans'
import {
    getFeatureDescription,
    listedPlanFeatures,
    formatUsageLimit,
    formatSeatsLabel,
    PLAN_META,
    PLAN_RANK,
} from '../../lib/plans'

const { Tooltip } = ui

export interface PlanCardProps {
    plan: Plan
    currentPlanId?: string
    billingPeriod: BillingPeriod
    onUpgrade?: (planId: string) => void
    loading?: boolean
    /** Route paid self-hosted tiers through sales. */
    contactSales?: boolean
    upgradesDisabled?: boolean
    /** Stagger animation index — passed by the parent grid. */
    index?: number
}

const ease = [0.22, 1, 0.36, 1] as const
const DEFAULT_META = { accent: '#06b6d4', cta: 'Get started' }

// Direct port of apps/landing/src/components/landing/pricing-preview.tsx
// — same markup, same min-h slots, same accent treatment, same
// Tooltip-driven "+N more" pattern, same motion stagger entry. The
// only differences are click handler (button + onUpgrade rather
// than <Link to="/pricing">) and the addition of current-plan
// detection so the in-product Plans tab can mark "you are here".
export function PlanCard({
    plan,
    currentPlanId,
    billingPeriod,
    onUpgrade,
    loading,
    upgradesDisabled = false,
    contactSales = false,
    index = 0,
}: PlanCardProps) {
    const isCurrent = currentPlanId === plan.tier
    const isEnterprise = plan.tier === 'enterprise'
    const salesOnly = isEnterprise || (contactSales && plan.tier !== 'free')
    const meta = PLAN_META[plan.tier] ?? DEFAULT_META
    const isHighlighted = plan.highlight && !isCurrent
    const accent = `var(--es-plan-accent, ${meta.accent})`

    const currentRank = PLAN_RANK[currentPlanId || ''] ?? -1
    const thisRank = PLAN_RANK[plan.tier] ?? -1
    const isDowngrade = thisRank < currentRank && currentRank !== -1
    const showComingSoon = upgradesDisabled && !isCurrent && !salesOnly

    const yearly = billingPeriod === 'yearly'
    const displayPrice = plan.pricing.display ?? plan.pricing[billingPeriod]
    const isCustom = displayPrice === 'Custom'

    const enabledFeatures = listedPlanFeatures(plan.features)
    const keyUsageLimits = plan.usage_limits.slice(0, 2)
    const keyFeatures = enabledFeatures.slice(0, 3)
    const hiddenUsageLimits = plan.usage_limits.slice(keyUsageLimits.length)
    const hiddenFeatures = enabledFeatures.slice(keyFeatures.length)
    const hiddenCount =
        plan.usage_limits.length +
        enabledFeatures.length -
        (keyUsageLimits.length + keyFeatures.length)

    const ctaLabel = isCurrent
        ? 'Current plan'
        : salesOnly
        ? 'Contact sales'
        : showComingSoon
        ? 'Coming soon'
        : isDowngrade
        ? 'Switch plan'
        : meta.cta

    const ctaDisabled = isCurrent || loading || showComingSoon

}
