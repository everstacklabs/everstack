import { cn } from '@everstack/utils/functions/cn'

interface MetricBarProps {
    label: string
    value: number
    limit: number
    unit?: string
    description?: string
    formatter?: (value: number) => string
}

// Format numbers for display
const formatValue = (val: number) => {
    if (val >= 1_000_000_000) return `${(val / 1_000_000_000).toFixed(2)}B`
    if (val >= 1_000_000) return `${(val / 1_000_000).toFixed(2)}M`
    if (val >= 1_000) return `${(val / 1_000).toFixed(1)}K`
    return val.toLocaleString()
}

const formatCurrency = (val: number) => {
    return new Intl.NumberFormat('en-US', {
        style: 'currency',
        currency: 'USD',
        minimumFractionDigits: 2,
        maximumFractionDigits: 2,
    }).format(val)
}

export function MetricBar({ label, value, limit, unit = '', description, formatter }: MetricBarProps) {
    const isUnlimited = limit === -1
    const percentage = isUnlimited ? 0 : Math.min((value / limit) * 100, 100)

    // Determine color based on usage
    let barColor = 'bg-brand-secondary-500'

    if (!isUnlimited) {
        if (percentage >= 90) {
            barColor = 'bg-red-500'
        } else if (percentage >= 75) {
            barColor = 'bg-amber-500'
        }
    }

    const displayValue = formatter ? formatter(value) : unit === '$' ? formatCurrency(value) : formatValue(value)
    const displayLimit = formatter ? formatter(limit) : unit === '$' ? formatCurrency(limit) : isUnlimited ? '∞' : formatValue(limit)

}
