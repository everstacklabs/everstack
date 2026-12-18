import { replayMask } from '@/lib/replay-privacy'
import { useCallback } from 'react'
import dayjs from 'dayjs'
import { Download, RefreshCw } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { Route } from '@/routes/settings/events'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { TimeScopePill } from '@/components/layout/shell/time-scope-pill'
import { QuietIconButton, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { TIME_RANGE_LABELS } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'

interface EventsControlsProps {
    /** The window the page is showing: the URL's, clamped to `maxRange`. */
    range: TimeRangePreset
    isLoading?: boolean
    onRefresh?: () => void
    /** When set (e.g. "24h"), presets beyond this value are shown but not pickable. */
    maxRange?: string
    /** Offer search once there is something to search, or a search is on. */
    canSearch?: boolean
}

// Ordered from shortest to longest
const RANGE_ORDER: TimeRangePreset[] = ['15m', '6h', '12h', '24h', '3d', '7d', '14d', '30d', '90d', 'custom']

const PRESET_KEYS = RANGE_ORDER.filter((k): k is Exclude<TimeRangePreset, 'custom'> => k !== 'custom')

function rangeWords(range: TimeRangePreset, from?: string, to?: string): string {
    if (range !== 'custom') return TIME_RANGE_LABELS[range]
    if (!from || !to) return TIME_RANGE_LABELS.custom
    const a = dayjs(from)
    const b = dayjs(to)
    return `${a.format('MMM D, HH:mm')} to ${b.format(a.isSame(b, 'day') ? 'HH:mm' : 'MMM D, HH:mm')}`
}

/**
 * The audit log's toolbar row: search, Refresh, the time window and Export,
 * drawn in the shell's row through PageToolbar.
 */
export function EventsControls({ range, isLoading, onRefresh, maxRange, canSearch = true }: EventsControlsProps) {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    // Stable, so a search typed while events stream in still applies.
    const onSearch = useCallback(
        (q: string) => navigate({ search: (prev) => ({ ...prev, query: q || undefined }), replace: true }),
        [navigate],
    )

    const maxIdx = maxRange ? RANGE_ORDER.indexOf(maxRange as TimeRangePreset) : -1
    const presets = PRESET_KEYS.map((key) => {
        const beyond = maxIdx >= 0 && RANGE_ORDER.indexOf(key) > maxIdx
        return { key, label: TIME_RANGE_LABELS[key], disabled: beyond, note: beyond ? 'Enterprise plan' : undefined }
    })
    const custom = range === 'custom' && search.from && search.to ? { start: new Date(search.from), end: new Date(search.to) } : null

    return (
        <PageTabsTrailing>
            <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                {canSearch && (
                    <ToolbarSearch
                        compact
                        label="Search events"
                        placeholder="Search events"
                        value={search.query ?? ''}
                        onChange={onSearch}
                    />
                )}
                {onRefresh && (
                    <QuietIconButton
                        label="Refresh"
                        icon={<RefreshCw className={cn('size-3.5', isLoading && 'animate-spin')} />}
                        onClick={onRefresh}
                    />
                )}
                <TimeScopePill
                    label={rangeWords(range, search.from, search.to)}
                    presets={presets}
                    active={range}
                    custom={custom}
                    onPreset={(key) => {
                        // Presets past the plan's window are disabled; clamp anyway.
                        const idx = RANGE_ORDER.indexOf(key as TimeRangePreset)
                        const next =
                            maxIdx >= 0 && idx > maxIdx ? (maxRange as TimeRangePreset) : (key as TimeRangePreset)
                        navigate({ search: (prev) => ({ ...prev, range: next, from: undefined, to: undefined }) })
                    }}
                    onCustom={({ start, end }) =>
                        navigate({
                            search: (prev) => ({
                                ...prev,
                                range: 'custom',
                                from: start.toISOString(),
                                to: end.toISOString(),
                            }),
                        })
                    }
                />
                <Button
                    variant="outline"
                    className="h-7"
                    onClick={() => {
                        // TODO: Implement export functionality
                        console.log('Export events clicked')
                    }}
                >
                    <Download className="size-3.5" aria-hidden />
                    Export
                </Button>
            </div>
        </PageTabsTrailing>
    )
}
