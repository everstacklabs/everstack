/**
 * The Logs page's controls, drawn at the right end of the product tabs (see
 * PageTabsTrailing): the timeline toggle, Refresh while paused, the live
 * switch and time range as one pill, then the view tools.
 *
 * URL contract, unchanged from the old bar: pausing keeps the window you are
 * looking at; going live follows the last 15 minutes; a preset is always
 * live; a custom range is live only while it reaches the present.
 */
import dayjs from 'dayjs'
import type { ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { ChartColumn, ChevronDown, Play, RefreshCw } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { TIME_RANGE_LABELS, shouldBeLiveMode } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'
import { LogColumnManager } from './log-column-manager'
import { QUIET_ICON_BUTTON, SavedViews } from '@/components/traces/saved-views'

const { DateTimePicker, Popover, PopoverContent, PopoverTrigger, Tooltip, TooltipProvider } = ui

type Search = Record<string, unknown>
type Navigate = (options: { search: Search; replace?: boolean }) => void

const PRESETS = (Object.keys(TIME_RANGE_LABELS) as TimeRangePreset[]).filter((k) => k !== 'custom')

/** Short labels for the pill; the menu uses the long ones. */
const SHORT_LABELS: Partial<Record<TimeRangePreset, string>> = {
  '15m': 'Last 15 min',
  '6h': 'Last 6 hours',
  '12h': 'Last 12 hours',
  '24h': 'Last 24 hours',
}

/** The window in words: "last 15 minutes", or the custom span. */
export function rangePhrase(range: TimeRangePreset, from?: string, to?: string, short = false): string {
  if (range !== 'custom') {
    return short ? (SHORT_LABELS[range] ?? TIME_RANGE_LABELS[range]) : TIME_RANGE_LABELS[range]
  }
  if (!from || !to) return 'Custom range'
  const a = dayjs(from)
  const b = dayjs(to)
  const fmt = a.isSame(b, 'day') ? 'HH:mm:ss' : 'MMM D, HH:mm'
  return `${a.format(a.isSame(dayjs(), 'day') ? 'HH:mm:ss' : 'MMM D, HH:mm')} – ${b.format(fmt)}`
}

export function LogsViewControls({
  search,
  navigate,
  isLive,
  isLoading,
  onRefresh,
  timelineOpen,
  onTimelineToggle,
  rangeOpen,
  onRangeOpenChange,
  path = '/observability/logs',
  tools,
  summary,
}: {
  search: Search
  navigate: Navigate
  isLive: boolean
  isLoading?: boolean
  onRefresh: () => void
  timelineOpen: boolean
  onTimelineToggle: () => void
  rangeOpen: boolean
  onRangeOpenChange: (open: boolean) => void
  /** Where saved views of this page live. */
  path?: string
  /** The page's own view tools, before saved views (Logs: custom columns). */
  tools?: ReactNode
  /** What a saved view will keep, in words; defaults to the Logs filters. */
  summary?: string[]
}) {
  const range = ((search.range as TimeRangePreset | undefined) ?? '15m') as TimeRangePreset
  const from = typeof search.from === 'string' ? search.from : undefined
  const to = typeof search.to === 'string' ? search.to : undefined
  const custom = from && to ? { start: new Date(from), end: new Date(to) } : null

  const toggleLive = () =>
    navigate({
      search: isLive
        ? { ...search, live: 'false' }
        : { ...search, live: 'true', range: '15m', from: undefined, to: undefined },
    })
  const pickPreset = (preset: TimeRangePreset) => {
    navigate({ search: { ...search, range: preset, from: undefined, to: undefined, live: 'true' } })
    onRangeOpenChange(false)
  }
  const pickCustom = (r: { start: Date; end: Date }) => {
    navigate({
      search: {
        ...search,
        range: 'custom',
        from: r.start.toISOString(),
        to: r.end.toISOString(),
        live: shouldBeLiveMode('custom', r) ? 'true' : 'false',
      },
    })
    onRangeOpenChange(false)
  }

  return (
    <TooltipProvider>
      <Tooltip content={timelineOpen ? 'Hide timeline' : 'Show timeline'}>
        <button
          type="button"
          aria-label="Timeline"
          aria-pressed={timelineOpen}
          onClick={onTimelineToggle}
          className={cn(
            QUIET_ICON_BUTTON,
            timelineOpen && 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]',
          )}
        >
          <ChartColumn className="size-3.5" />
        </button>
      </Tooltip>

      {!isLive && (
        <Tooltip content="Refresh">
          <button type="button" aria-label="Refresh" onClick={onRefresh} className={QUIET_ICON_BUTTON}>
            <RefreshCw className={cn('size-3.5', isLoading && 'animate-spin')} />
          </button>
        </Tooltip>
      )}

      <Popover open={rangeOpen} onOpenChange={onRangeOpenChange}>
        <div className="flex h-7 shrink-0 items-stretch overflow-hidden rounded-md bg-[var(--es-control-bg)] text-sm text-brand-main-50 shadow-[0_0_0_0.5px_var(--es-edge-strong)]">
          <Tooltip content={isLive ? 'Pause the live tail' : 'Go live: follow the last 15 minutes'}>
            <button
              type="button"
              aria-pressed={isLive}
              onClick={toggleLive}
              className="inline-flex items-center gap-1.5 px-2.5 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)]"
            >
              {isLive ? (
                <span className="relative grid size-2 place-items-center" aria-hidden>
                  <span className="absolute size-2 rounded-full bg-brand-secondary-500/60 motion-safe:animate-ping" />
                  <span className="relative size-2 rounded-full bg-brand-secondary-500" />
                </span>
              ) : (
                <Play className="size-3 text-brand-main-400" aria-hidden />
              )}
              {isLive ? 'Live' : 'Paused'}
            </button>
          </Tooltip>
          <PopoverTrigger asChild>
            <button
              type="button"
              aria-label="Time range"
              className="inline-flex items-center gap-1.5 border-l border-[var(--es-edge-strong)] pr-2 pl-2.5 tabular-nums outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)] data-[state=open]:bg-[var(--es-press)]"
            >
              <span className="whitespace-nowrap">{rangePhrase(range, from, to, true)}</span>
              <ChevronDown className="size-3.5 text-brand-main-400" aria-hidden />
            </button>
          </PopoverTrigger>
        </div>
        <PopoverContent align="end" sideOffset={6} className="w-auto max-w-[calc(100vw-2rem)] p-0">
          <DateTimePicker
            dateRange={custom}
            onDateRangeChange={pickCustom}
            onOpenChange={onRangeOpenChange}
            presets={PRESETS.map((preset) => ({
              label: TIME_RANGE_LABELS[preset],
              active: preset === range,
              onSelect: () => pickPreset(preset),
            }))}
          />
        </PopoverContent>
      </Popover>

      <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-[var(--es-edge-strong)]" />

      {tools ?? <LogColumnManager />}
      <SavedViews
        quiet
        summary={
          summary ?? [
            isLive ? 'Live' : 'Paused',
            rangePhrase(range, from, to),
            ...(search.status === 'error' ? ['Failed only'] : []),
          ]
        }
        path={path}
        search={search}
        onApply={(s) => navigate({ search: s, replace: true })}
      />
    </TooltipProvider>
  )
}
