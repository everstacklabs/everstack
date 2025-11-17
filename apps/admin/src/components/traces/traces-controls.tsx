import { Route } from '@/routes/observability/traces'
import { ObservabilityControls } from '@/components/common/observability-controls'
import type { TimeRangePreset } from '@/stores/logs-store'

interface TracesControlsProps {
    isLoading?: boolean
    onRefresh?: () => void
}

export function TracesControls({ isLoading, onRefresh }: TracesControlsProps) {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()

    // Parse URL params
    const isLiveMode = search.live === 'true'
    const timeRange = search.range as TimeRangePreset

    return (
        <ObservabilityControls
            search={search}
            navigate={navigate}
            isLiveMode={isLiveMode}
            timeRange={timeRange}
            searchPlaceholder="Search Traces..."
            isLoading={isLoading}
            onRefresh={onRefresh}
        />
    )
}


