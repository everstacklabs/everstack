import { Icon } from '@iconify/react'
import { cn } from '@everstack/utils/functions/cn'
import { ui } from '@everstack/ui'
import type { Plan, BillingPeriod } from '../../lib/plans'

const { Tooltip } = ui

export interface PlanCardProps {
    plan: Plan
    currentPlanId?: string
    billingPeriod: BillingPeriod
    onUpgrade?: (planId: string) => void
    loading?: boolean
    upgradesDisabled?: boolean
    index?: number
}





