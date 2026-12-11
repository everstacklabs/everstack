import { useState, useMemo } from 'react'
import { useCollections, useMemoryAnalytics } from '@/hooks/deployments/use-memory'
import { Button } from '@everstack/ui/components'
import { SkelBlock } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageViews } from '@/components/layout/shell/page-views'
import { MemoryAnalyticsChart } from './memory-analytics-chart'
import { MemoryServiceError } from '@/server/memory'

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

export function OverviewTab({ onCreate }: { onCreate: () => void }) {
    const { data: collections, isLoading, error } = useCollections()
    const [timeRange, setTimeRange] = useState<TimeRange>('24h')

    const { from, to } = useMemo(() => getTimeRange(timeRange), [timeRange])
    const { data: analytics, isLoading: analyticsLoading } = useMemoryAnalytics(from, to)

    if (isLoading) {
        return (
            <div role="status" aria-label="Loading memory overview" className="space-y-6 px-4 py-3">
                <div className="grid grid-cols-2 gap-4 md:grid-cols-4">
                    {Array.from({ length: 4 }, (_, i) => (
                        <SkelBlock key={i} className="h-[74px] rounded-lg" />
                    ))}
                </div>
                <SkelBlock className="h-[150px] rounded-lg" />
            </div>
        )
    }

    if (error) {
        const isServiceDown = error instanceof MemoryServiceError && error.detail.includes('connection refused')
        return (
            <ListEmpty
                icon={isServiceDown ? 'lucide:cloud-off' : 'lucide:triangle-alert'}
                title={isServiceDown ? 'Memory service unavailable' : 'Could not load the overview'}
                action={
                    <Button variant="outline" onClick={() => window.location.reload()}>
                        Retry
                    </Button>
                }
            >
                {error.message}
            </ListEmpty>
        )
    }

    if (!collections || collections.length === 0) {
        return (
            <ListEmpty
                icon="lucide:brain"
                title="No collections yet"
                action={<Button onClick={onCreate}>Create collection</Button>}
            >
                Create a collection to start storing vector memories and see its stats here.
            </ListEmpty>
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

    return (
        <div className="space-y-6 overflow-y-auto px-4 py-3">
            {/* Summary Stats */}
            <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                <StatCard label="Total collections" value={String(collections.length)} />
                <StatCard label="Total documents" value={totalDocs.toLocaleString()} />
                <StatCard
                    label="Embedding models"
                    value={String(embeddingModels.size)}
                    subtitle={[...embeddingModels].join(', ')}
                />
                <StatCard label="Distance metrics" value={String(Object.keys(metricCounts).length)} subtitle={metricSummary} />
            </div>

            {/* Usage Analytics */}
            <div className="space-y-3">
                <div className="flex items-center justify-between">
                    <h3 className="text-sm font-medium text-brand-main-200">Usage analytics</h3>
                    <PageViews<TimeRange>
                        label="Time range"
                        value={timeRange}
                        onChange={setTimeRange}
                        tabs={TIME_RANGES}
                    />
                </div>

                <div className="border border-brand-main-600 rounded-lg overflow-hidden">
                    {analyticsLoading ? (
                        <div role="status" aria-label="Loading analytics">
                            <SkelBlock className="h-[150px] rounded-none" />
                        </div>
                    ) : (
                        <MemoryAnalyticsChart buckets={analytics?.buckets ?? []} />
                    )}
                </div>

                {/* Analytics stat cards */}
                <div className="grid grid-cols-3 gap-4">
                    <StatCard
                        label="Requests"
                        value={analytics?.totalRequests?.toLocaleString() ?? '0'}
                    />
                    <StatCard
                        label="Avg latency"
                        value={analytics ? `${analytics.avgLatencyMs.toFixed(0)}ms` : '-'}
                    />
                    <StatCard
                        label="Error rate"
                        value={`${errorRate}%`}
                    />
                </div>
            </div>

            {/* Top Collections */}
            {analytics && analytics.topCollections.length > 0 && (
                <div className="space-y-2">
                    <h3 className="text-sm font-medium text-brand-main-200">Top collections</h3>
                    <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg divide-y divide-brand-main-600">
                        {analytics.topCollections.map((c) => (
                            <div key={c.collectionName} className="flex items-center justify-between px-3 py-2">
                                <span className="truncate text-sm text-brand-main-50">{c.collectionName}</span>
                                <span className="ml-2 shrink-0 text-xs text-brand-main-300">{c.requestCount} requests</span>
                            </div>
                        ))}
                    </div>
                </div>
            )}
        </div>
    )
}

function StatCard({ label, value, subtitle }: { label: string; value: string; subtitle?: string }) {
    return (
        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-3">
            <p className="mb-1 text-xs text-brand-main-300">{label}</p>
            <p className="truncate text-xl font-bold text-brand-main-50">{value}</p>
            {subtitle && <p className="truncate text-[11px] text-brand-main-400">{subtitle}</p>}
        </div>
    )
}
