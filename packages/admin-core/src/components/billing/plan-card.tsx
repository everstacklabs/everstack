import { Icon } from '@iconify/react'
import { cn } from '@everstack/utils/functions/cn'
import { ui } from '@everstack/ui'
import type { Plan, BillingPeriod } from '../../lib/plans'
import {
    getFeatureDescription,
    formatUsageLimit,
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

//
//   ┌──────────────────────────────────────────┐
//   │                                          │
//   │  ╰────────────────────────────────╯      │
//   │                                          │
//   │  ┌──────────────────────────────────┐    │
//   │  └──────────────────────────────────┘    │
//   └──────────────────────────────────────────┘
//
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
    const isHighlighted = plan.highlight && !isCurrent

    const currentRank = PLAN_RANK[currentPlanId || ''] ?? -1
    const thisRank = PLAN_RANK[plan.tier] ?? -1
    const isDowngrade = thisRank < currentRank && currentRank !== -1

    const yearly = billingPeriod === 'yearly'
    const isCustom = displayPrice === 'Custom'






    const ctaDisabled = isCurrent || loading || showComingSoon

}




