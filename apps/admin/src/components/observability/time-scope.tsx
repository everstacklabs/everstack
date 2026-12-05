/**
 * The Observability pages' time scope in the product tab row: a quiet
 * Refresh whose tooltip says when the data was last updated, then one pill
 * for the window and, where the page has them, the bucket size and Compare
 * ("Last 24 hours · Hourly"). Wrap in PageTabsTrailing.
 */
import dayjs from 'dayjs'
import { RefreshCw } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { TimeScopeOptions, TimeScopePill, TimeScopeToggle } from '@/components/layout/shell/time-scope-pill'
import { RANGE_PRESETS, type RangeKey, type RangePreset } from './metrics/time-window'

export const RANGE_WORDS: Record<RangePreset, string> = {
  '15m': 'Last 15 minutes',
  '1h': 'Last hour',
  '6h': 'Last 6 hours',
  '12h': 'Last 12 hours',
  '24h': 'Last 24 hours',
  '3d': 'Last 3 days',
  '7d': 'Last 7 days',
  '14d': 'Last 14 days',
  '30d': 'Last 30 days',
}

/** The window in words: a preset's name, or the custom span. */
export function rangeWords(range: RangeKey, from?: string, to?: string): string {
  if (range !== 'custom') return RANGE_WORDS[range]
  if (!from || !to) return 'Custom range'
  const a = dayjs(from)
  const b = dayjs(to)
  return `${a.format('MMM D, HH:mm')} to ${b.format(a.isSame(b, 'day') ? 'HH:mm' : 'MMM D, HH:mm')}`
}

const PRESETS = RANGE_PRESETS.map((p) => ({ key: p.key, label: RANGE_WORDS[p.key] }))

export function ObservabilityTimeControls<G extends string>({
  range,
  from,
  to,
  onRangeChange,
  onCustomRangeChange,
  granularity,
  compare,
  updatedAt,
  isFetching,
  onRefresh,
}: {
  range: RangeKey
  from?: string
  to?: string
  onRangeChange: (range: RangePreset) => void
  onCustomRangeChange: (range: { start: Date; end: Date }) => void
  /** The bucket size, when the page draws series. */
  granularity?: {
    value: G
    options: ReadonlyArray<{ value: G; label: string }>
    onChange: (value: G) => void
  }
  /** Overlay the previous period, when the page can. */
  compare?: { value: boolean; hint: string; onChange: (value: boolean) => void }
  /** When the page's data last arrived (ms), for the Refresh tooltip. */
  updatedAt?: number
  isFetching?: boolean
  onRefresh: () => void
}) {
  const custom = range === 'custom' && from && to ? { start: new Date(from), end: new Date(to) } : null
  const bucket = granularity?.options.find((o) => o.value === granularity.value)?.label
  return (
    <>
      <QuietIconButton
        label="Refresh"
        tooltip={updatedAt ? `Refresh · Updated ${dayjs(updatedAt).format('HH:mm:ss')}` : 'Refresh'}
        icon={<RefreshCw className={cn('size-3.5', isFetching && 'animate-spin')} />}
        onClick={onRefresh}
      />
      <TimeScopePill
        label={bucket ? `${rangeWords(range, from, to)} · ${bucket}` : rangeWords(range, from, to)}
        presets={PRESETS}
        active={range}
        custom={custom}
        onPreset={(key) => onRangeChange(key as RangePreset)}
        onCustom={onCustomRangeChange}
      >
        {(granularity || compare) && (
          <>
            {granularity && (
              <TimeScopeOptions
                label="Bucket size"
                value={granularity.value}
                options={granularity.options}
                onChange={granularity.onChange}
              />
            )}
            {compare && (
              <TimeScopeToggle
                label="Compare with the previous period"
                hint={compare.hint}
                checked={compare.value}
                onChange={compare.onChange}
              />
            )}
          </>
        )}
      </TimeScopePill>
    </>
  )
}
