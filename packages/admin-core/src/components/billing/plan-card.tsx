import { Icon } from '@iconify/react'
import { cn } from '@everstack/utils/functions/cn'
import type { Plan, BillingPeriod } from '../../lib/plans'

export interface PlanCardProps {
    plan: Plan
    currentPlanId?: string
    billingPeriod: BillingPeriod
    onUpgrade?: (planId: string) => void
    loading?: boolean
    upgradesDisabled?: boolean
}








