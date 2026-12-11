import { cn } from '@everstack/utils/functions/cn'

interface MetricBarProps {
    label: string
    value: number
    /** The limit; -1 means there is none. */
    limit: number
    unit?: string
    description?: string
    formatter?: (value: number) => string
    /** Keep the bar grey: more of this share is not a warning (a cache hit rate). */
    neutral?: boolean
}

// Format numbers for display
export const formatValue = (val: number) => {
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

/** A bar's fill: neutral, and coloured only when the limit is close enough to act on. */
export function meterFill(percentage: number) {
    if (percentage >= 90) return 'bg-danger-solid'
    if (percentage >= 75) return 'bg-warning-solid'
    return 'bg-brand-main-300'
}

/**
 * A thin track with a fill, for a share of a limit. `neutral` keeps the fill
 * grey for a share where more is not a warning (a cache hit rate).
 */
export function MeterTrack({ percentage, neutral, className }: { percentage: number; neutral?: boolean; className?: string }) {
    return (
        <div aria-hidden="true" className={cn('h-1 w-full overflow-hidden rounded-full bg-[var(--es-control-bg)]', className)}>
            <div
                className={cn('h-full rounded-full transition-[width] duration-500', neutral ? 'bg-brand-main-300' : meterFill(percentage))}
                style={{ width: `${Math.min(Math.max(percentage, 0), 100)}%` }}
            />
        </div>
    )
}

/**
 * A row in a settings card for one measure against its limit: the label and
 * a supporting line on the left, the value and its limit on the right, and a
 * bar under both when there is a limit.
 */
export function MetricBar({ label, value, limit, unit = '', description, formatter, neutral }: MetricBarProps) {
    const isUnlimited = limit === -1
    // A positive value against a zero limit is over it, not empty.
    const percentage = isUnlimited ? 0 : limit <= 0 ? (value > 0 ? 100 : 0) : Math.min((value / limit) * 100, 100)

    const format = (val: number) => (formatter ? formatter(val) : unit === '$' ? formatCurrency(val) : formatValue(val))
    const remaining = formatter ? formatter(limit - value) : format(Math.max(0, limit - value))

    const detail = [
        description,
        isUnlimited ? 'No limit' : `${percentage.toFixed(1)}% used`,
        !isUnlimited && `${remaining} remaining`,
    ].filter(Boolean).join(' · ')

    return (
        <div className="border-t border-[var(--es-edge)] py-3">
            <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                <div className="min-w-0 flex-1">
                    <div className="text-[13px] text-brand-main-100">{label}</div>
                    <div className="mt-0.5 text-xs text-brand-main-400">{detail}</div>
                </div>
                <div className="shrink-0 text-right font-mono text-[13px] tabular-nums text-brand-main-50">
                    {format(value)}
                    {!isUnlimited && <span className="text-brand-main-400"> of {format(limit)}</span>}
                </div>
            </div>
            {!isUnlimited && <MeterTrack percentage={percentage} neutral={neutral} className="mt-2" />}
        </div>
    )
}
