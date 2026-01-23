import { cn } from '@everstack/utils/functions/cn'
import { Icon } from '@iconify/react'

interface UsageMeterProps {
    label: string
    value: number
    max: number
    unit?: string
    description?: string
    showThresholds?: boolean
}

export function UsageMeter({ label, value, max, unit = '', description, showThresholds = true }: UsageMeterProps) {
    const isUnlimited = max === -1
    const percentage = isUnlimited ? 0 : Math.min((value / max) * 100, 100)

    // Determine color based on usage
    let colorClass = 'bg-brand-secondary-500'
    let ringColor = 'ring-brand-secondary-500/20'
    if (!isUnlimited) {
        if (percentage >= 90) {
            colorClass = 'bg-red-500'
            ringColor = 'ring-red-500/20'
        } else if (percentage >= 75) {
            colorClass = 'bg-amber-500'
            ringColor = 'ring-amber-500/20'
        }
    }

    // Format numbers for display
    const formatValue = (val: number) => {
        if (val >= 1_000_000) return `${(val / 1_000_000).toFixed(1)}M`
        if (val >= 1_000) return `${(val / 1_000).toFixed(1)}K`
        return val.toLocaleString()
    }

}
