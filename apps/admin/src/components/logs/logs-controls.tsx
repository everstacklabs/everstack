import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'
import { ui } from '@everstack/ui'
import { InputWithIcon } from '@everstack/ui/components'
import { Play, RefreshCcw, Search } from 'lucide-react'
import { cn } from '@/lib/utils'
import { Route } from '@/routes/observability/logs'

const { Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Tooltip, TooltipProvider } = ui

interface LogsControlsProps {
    isLoading?: boolean
    onRefresh?: () => void
}

export function LogsControls({ isLoading, onRefresh }: LogsControlsProps) {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()

    // Parse URL params
    const isLiveMode = search.live === 'true'
    const timeRange = search.range as TimeRangePreset

    return (
        <div className="flex items-center gap-3 rounded bg-brand-main-950 border border-brand-main-600/50 p-1.5 mb-1 h-12 w-full">
            {/* Live/Pause Toggle */}
            <Button
                variant={isLiveMode ? 'muted' : 'outline'}
                onClick={() => navigate({
                    search: {
                        ...search,
                        live: !isLiveMode ? 'true' : 'false'
                    }
                })}
                className="gap-2 rounded-sm"
            >
                {isLiveMode ? (
                    <>
                        <div className="relative flex items-center justify-center">
                            <div className="relative inline-flex mr-1">
                                <div className="w-2 h-2 bg-brand-secondary-500 rounded-full"></div>
                                <div className="w-2 h-2 bg-brand-secondary-500 rounded-full absolute top-0 left-0 animate-ping"></div>
                                <div className="w-2 h-2 bg-brand-secondary-500 rounded-full absolute top-0 left-0 animate-pulse"></div>
                            </div>
                        </div>
                        <span>Live</span>
                    </>
                ) : (
                    <>
                        <Play className="size-4" />
                        <span>Paused</span>
                    </>
                )}
            </Button>

            <InputWithIcon
                icon={<Search className="size-4 text-white/50" />}
                placeholder="Search Logs..."
                value={search.query || ''}
                onChange={(e) => {
                    navigate({
                        search: {
                            ...search,
                            query: e.target.value || undefined
                        }
                    })
                }}
                className="w-full flex-1"
            />

            {/* Time Range Selector - Always Visible */}
            <div className="flex items-center gap-2">
                <Select
                    value={timeRange}
                    onValueChange={(value) => navigate({
                        search: {
                            ...search,
                            range: value as TimeRangePreset,
                            // Clear custom range when selecting preset
                            from: undefined,
                            to: undefined
                        }
                    })}
                >
                    <SelectTrigger className="w-[200px] h-8 text-xs border-brand-main-600 space-x-3">
                        <div className="flex items-center gap-2">
                            <div className="bg-brand-main-600 rounded px-2 py-0.5 text-xs text-white">
                                {/* selected time range label key */}
                                {Object.keys(TIME_RANGE_LABELS).find(key => key === timeRange)}
                            </div>
                            <SelectValue />
                        </div>
                    </SelectTrigger>
                    <SelectContent>
                        {Object.keys(TIME_RANGE_LABELS).map((option) => (
                            <SelectItem key={option} value={option as TimeRangePreset}>
                                {TIME_RANGE_LABELS[option as TimeRangePreset]}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </div>
            {
                !isLiveMode && (
                    <TooltipProvider>
                        <Tooltip content="Refresh Logs">
                            <Button variant="outline" size="sm" onClick={() => {
                                onRefresh?.()
                            }} className={cn("py-4 cursor-pointer flex items-center justify-center")}>
                                <RefreshCcw className={cn("size-4", isLoading && "animate-spin")} />
                            </Button>
                        </Tooltip>
                    </TooltipProvider>
                )
            }
        </div>
    )
}
