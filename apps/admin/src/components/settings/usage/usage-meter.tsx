import { cn } from '@everstack/utils/functions/cn'

interface UsageMeterProps {
    label: string
    value: number
    max: number
    unit?: string
    description?: string
}

export function UsageMeter({ label, value, max, unit = '', description }: UsageMeterProps) {
    const isUnlimited = max === -1
    const percentage = isUnlimited ? 0 : Math.min((value / max) * 100, 100)

    // Determine color based on usage
    let colorClass = 'bg-brand-main-500'
    if (!isUnlimited) {
        if (percentage >= 90) colorClass = 'bg-red-500'
        else if (percentage >= 75) colorClass = 'bg-yellow-500'
    }

    return (
        <div className="space-y-2">
            <div className="flex items-center justify-between text-sm">
                <div className="space-y-0.5">
                    <div className="font-medium text-white/90">{label}</div>
                    {description && (
                        <div className="text-xs text-white/50">{description}</div>
                    )}
                </div>
                <div className="text-right">
                    <div className="font-mono font-medium text-white/90">
                        {value.toLocaleString()}{unit}
                        <span className="text-white/40 mx-1">/</span>
                        {isUnlimited ? '∞' : max.toLocaleString()}{unit}
                    </div>
                </div>
            </div>

            <div className="h-2 w-full overflow-hidden rounded-full bg-white/5">
                <div
                    className={cn("h-full transition-all duration-500 ease-out", colorClass)}
                    style={{ width: `${isUnlimited ? 100 : percentage}%`, opacity: isUnlimited ? 0.3 : 1 }}
                />
            </div>
        </div>
    )
}
