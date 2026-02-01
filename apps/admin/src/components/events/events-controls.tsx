import { Route } from '@/routes/settings/events'
import { ObservabilityControls } from '@/components/common/observability-controls'

interface EventsControlsProps {
    isLoading?: boolean
    onRefresh?: () => void
}

export function EventsControls({ isLoading, onRefresh }: EventsControlsProps) {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()

    const timeRange = search.range as any

    return (
        <ObservabilityControls
            search={search}
            navigate={navigate}
            showLiveToggle={false}
            isLiveMode={false}
            timeRange={timeRange}
            searchPlaceholder="Search Events..."
            isLoading={isLoading}
            onRefresh={onRefresh}
        />
    )
}
