import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import { useLogsStore, type TimeRangePreset } from '@/stores/logs-store'
import { Iconify, ui } from '@everstack/ui'
import { InputWithIcon } from '@everstack/ui/components'
import { Calendar1, Loader2, Play, RefreshCcw, Search } from 'lucide-react'
import { useSearch } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import { cn } from '@/lib/utils'

const { Button, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Tooltip, TooltipProvider } = ui

interface LogsControlsProps {
    isLoading?: boolean
    onRefresh?: () => void
}

export function LogsControls({ isLoading, onRefresh }: LogsControlsProps) {
    const { isLiveMode, timeRange, setLiveMode, setTimeRange } = useLogsStore()
    const queryClient = useQueryClient()
    const search = useSearch({ strict: false })
    const timeRangeOptions: TimeRangePreset[] = [
        '15m',
        '1h',
        '24h',
        '3d',
        '7d',
        '14d',
        '30d',
        '90d',
    ]

    return (
        <div className="flex items-center gap-3 rounded bg-brand-main-950 border border-brand-main-600/50 p-1.5 mb-1 h-12 w-full">
            {/* Live/Pause Toggle */}
            <Button
                variant={isLiveMode ? 'muted' : 'outline'}
                onClick={() => setLiveMode(!isLiveMode)}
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

            <div className="h-6 w-px bg-white/10" />

            <InputWithIcon
                icon={<Search className="size-4 text-white/50" />}
                placeholder="Search Logs..."
                value={(search as any).query as string}
                onChange={(e) => {
                    (search as any).query = e.target.value
                }}
                className="w-full flex-1"
            />
            <div className="h-6 w-px bg-white/10" />
            {/* Time Range Selector - Always Visible */}
            <div className="flex items-center gap-2">
                <Select
                    value={timeRange}
                    onValueChange={(value) => setTimeRange(value as TimeRangePreset)}
                >
                    <SelectTrigger className="w-[160px] h-8 text-xs  border-brand-main-600">
                        <div className="flex items-center gap-2">
                            <Iconify.Icon icon="basil:calendar-outline" className="size-4 text-white" />
                            <SelectValue />
                        </div>
                    </SelectTrigger>
                    <SelectContent>
                        {timeRangeOptions.map((option) => (
                            <SelectItem key={option} value={option}>
                                {TIME_RANGE_LABELS[option]}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </div>
            {!isLiveMode && <div className="h-6 w-px bg-white/10" />}
            {
                !isLiveMode && (
                    <TooltipProvider>
                        <Tooltip content="Refresh Logs">
                            <Button variant="outline" size="sm" onClick={() => {
                                onRefresh?.()
                                queryClient.invalidateQueries({ queryKey: ['logs'] })
                            }} className={cn("p-2 cursor-pointer flex items-center justify-center")}>
                                <RefreshCcw className={cn("size-4", isLoading && "animate-spin")} />
                            </Button>
                        </Tooltip>
                    </TooltipProvider>
                )
            }

            {/* {isLoading && (
                <div className="ml-auto mr-2 flex items-center gap-2 text-white/60">
                    <Loader2 className="size-4 text-brand-secondary-500 animate-spin" />
                </div>
            )} */}
        </div>
    )
}
