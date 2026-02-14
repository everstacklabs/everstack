import { useState, useMemo } from 'react'
import { useCollections, useMemoryAnalytics } from '@/hooks/deployments/use-memory'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { MemoryAnalyticsChart } from './memory-analytics-chart'

type TimeRange = '1h' | '6h' | '24h' | '7d' | '30d'

const TIME_RANGES: { key: TimeRange; label: string }[] = [
    { key: '1h', label: '1h' },
    { key: '6h', label: '6h' },
    { key: '24h', label: '24h' },
    { key: '7d', label: '7d' },
    { key: '30d', label: '30d' },
]

function getTimeRange(range: TimeRange): { from: string; to: string } {
    const now = new Date()
    const to = now.toISOString()
    const ms: Record<TimeRange, number> = {
        '1h': 3600000,
        '6h': 21600000,
        '24h': 86400000,
        '7d': 604800000,
        '30d': 2592000000,
    }
    const from = new Date(now.getTime() - ms[range]).toISOString()
    return { from, to }
}

export function OverviewTab() {
    const { data: collections, isLoading, error } = useCollections()
    const [timeRange, setTimeRange] = useState<TimeRange>('24h')

    const { from, to } = useMemo(() => getTimeRange(timeRange), [timeRange])
    const { data: analytics, isLoading: analyticsLoading } = useMemoryAnalytics(from, to)

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/70">
                <Loader loaderText="Loading memory overview..." />
            </div>
        )
    }

    if (error) {
        return (
            <div className="flex-1 flex items-center justify-center text-red-400">
                Error loading overview: {error.message}
            </div>
        )
    }

    if (!collections || collections.length === 0) {
        return (
            <div className="flex-1 flex flex-col items-center justify-center gap-4 text-white/60">
                <span className="bg-brand-secondary-200 rounded-md p-2 inline-block">
                    <Iconify.Icon icon="lucide:brain" className="size-10 text-brand-secondary-700" />
                </span>
                <div className="text-center">
                    <p className="text-lg font-medium text-white/80">No memory collections yet</p>
                    <p className="text-sm text-white/50 mt-1">Create a collection to start storing vector memories and see stats here.</p>
                </div>
            </div>
        )
    }

    const totalDocs = collections.reduce((acc, c) => acc + c.documentCount, 0)
    const embeddingModels = new Set(collections.map((c) => c.embeddingModel || 'default'))
    const metricCounts = collections.reduce<Record<string, number>>((acc, c) => {
        const m = c.distanceMetric || 'cosine'
        acc[m] = (acc[m] || 0) + 1
        return acc
    }, {})
    const metricSummary = Object.entries(metricCounts)
        .map(([m, count]) => `${m} (${count})`)
        .join(', ')

    const errorRate = analytics && analytics.totalRequests > 0
        ? ((analytics.totalErrors / analytics.totalRequests) * 100).toFixed(1)
        : '0.0'

}

function StatCard({ label, value, subtitle }: { label: string; value: string; subtitle?: string }) {
    return (
        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-3">
            <p className="text-xs text-white/50 mb-1">{label}</p>
            <p className="text-xl font-bold text-white truncate">{value}</p>
            {subtitle && <p className="text-[11px] text-white/30 truncate">{subtitle}</p>}
        </div>
    )
}
