import type { TimeRangePreset, CustomTimeRange } from '@/stores/logs-store'

export interface TimeRangeResult {
    from: string
    to: string
}

export const TIME_RANGE_LABELS: Record<TimeRangePreset, string> = {
    '15m': 'Last 15 minutes',
    '1h': 'Last 1 hour',
    '24h': 'Last 24 hours',
    '3d': 'Last 3 days',
    '7d': 'Last 7 days',
    '14d': 'Last 14 days',
    '30d': 'Last 30 days',
    '90d': 'Last 90 days',
    'custom': 'Custom range',
}

const TIME_RANGE_MS: Record<Exclude<TimeRangePreset, 'custom'>, number> = {
    '15m': 15 * 60 * 1000,
    '1h': 60 * 60 * 1000,
    '24h': 24 * 60 * 60 * 1000,
    '3d': 3 * 24 * 60 * 60 * 1000,
    '7d': 7 * 24 * 60 * 60 * 1000,
    '14d': 14 * 24 * 60 * 60 * 1000,
    '30d': 30 * 24 * 60 * 60 * 1000,
    '90d': 90 * 24 * 60 * 60 * 1000,
}

export function calculateTimeRange(
    preset: TimeRangePreset,
    custom?: CustomTimeRange | null
): TimeRangeResult {
    if (preset === 'custom' && custom) {
        return {
            from: custom.start.toISOString(),
            to: custom.end.toISOString(),
        }
    }

    // If preset is 'custom' but no custom range provided, fall back to default
    const safePreset = (preset === 'custom' ? '15m' : preset) as Exclude<TimeRangePreset, 'custom'>

    const now = new Date()
    const ms = TIME_RANGE_MS[safePreset]
    const from = new Date(now.getTime() - ms)

    return {
        from: from.toISOString(),
        to: now.toISOString(),
    }
}

