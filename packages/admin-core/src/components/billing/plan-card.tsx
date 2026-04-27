import { Icon } from '@iconify/react'
import { cn } from '@everstack/utils/functions/cn'
import { ui } from '@everstack/ui'
import type { Plan, BillingPeriod } from '../../lib/plans'
import {
    getFeatureDescription,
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
    upgradesDisabled?: boolean
}

const DEFAULT_META = { accent: '#06b6d4', cta: 'Get started' }

//
export function PlanCard({
    plan,
    currentPlanId,
    billingPeriod,
    onUpgrade,
    loading,
    upgradesDisabled = false,
}: PlanCardProps) {
    const isCurrent = currentPlanId === plan.tier
    const isEnterprise = plan.tier === 'enterprise'
    const meta = PLAN_META[plan.tier] ?? DEFAULT_META
    const isHighlighted = plan.highlight && !isCurrent

    const currentRank = PLAN_RANK[currentPlanId || ''] ?? -1
    const thisRank = PLAN_RANK[plan.tier] ?? -1
    const isDowngrade = thisRank < currentRank && currentRank !== -1

    const yearly = billingPeriod === 'yearly'
    const isCustom = displayPrice === 'Custom'

    const keyFeatures = enabledFeatures.slice(0, 3)
    const hiddenFeatures = enabledFeatures.slice(keyFeatures.length)



    const ctaDisabled = isCurrent || loading || showComingSoon

}
