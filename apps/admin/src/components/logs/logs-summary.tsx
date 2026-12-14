/**
 * The window in one sentence, under the list: how many requests, over what
 * span, how many failed, and whether it is live. Each underlined phrase is
 * the control for it: the span opens the range menu, the failures filter
 * the list, the live state pauses or resumes.
 *
 * Counts come from the logs loaded so far. While older ones are still to
 * load the sentence says "loaded" rather than state a total.
 */
import { Play } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'

const PHRASE =
  'rounded-sm font-medium text-brand-main-200 underline decoration-dashed decoration-[var(--es-edge-strong)] decoration-1 underline-offset-4 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

function n(v: number) {
  return v.toLocaleString()
}

function ms(v: number) {
  return v < 1000 ? `${Math.round(v)} ms` : `${(v / 1000).toFixed(v < 10_000 ? 2 : 1)} s`
}

export function LogsSummary({
  total,
  failed,
  p50,
  partial,
  rangeText,
  isLive,
  errorsOnly,
  onRangeClick,
  onErrorsToggle,
  onLiveToggle,
  onLoadMore,
  isFetchingMore,
  noun = ['request', 'requests'],
  estimatedCost,
  filterCount = 0,
  onClearFilters,
}: {
  total: number
  failed: number
  p50: number | null
  /** Older requests in the window are not loaded yet. */
  partial: boolean
  /** "last 15 minutes", or the custom span. */
  rangeText: string
  isLive: boolean
  errorsOnly: boolean
  onRangeClick: () => void
  onErrorsToggle: () => void
  onLiveToggle: () => void
  /** Load older logs by hand; set while the list is filtered. */
  onLoadMore?: () => void
  isFetchingMore?: boolean
  /** What a row is, singular and plural. */
  noun?: [string, string]
  /** Estimate for visible traces, including any missing price qualifier. */
  estimatedCost?: string
  /** Filters narrowing the list; the sentence says so and offers to clear them. */
  filterCount?: number
  onClearFilters?: () => void
}) {
  const preset = rangeText.startsWith('Last ')
  return (
    <div className="flex h-9 shrink-0 items-center gap-2.5 border-t border-[var(--es-edge)] px-4 text-[13px] text-brand-main-450 tabular-nums">
      {isLive ? (
        <span aria-hidden className="size-2 shrink-0 rounded-full bg-brand-main-50" />
      ) : (
        <Play aria-hidden className="size-2.5 shrink-0 text-brand-main-400" />
      )}
      <p className="min-w-0 truncate">
        <span className="font-medium text-brand-main-200">
          {n(total)}
          {partial ? '+' : ''} {total === 1 ? noun[0] : noun[1]}
          {partial ? ' loaded' : ''}
        </span>{' '}
        {filterCount > 0 && (
          <>
            matching{' '}
            <span className="font-medium text-brand-main-200">
              {filterCount} {filterCount === 1 ? 'filter' : 'filters'}
            </span>{' '}
          </>
        )}
        {preset ? 'in the ' : 'from '}
        <button type="button" onClick={onRangeClick} className={PHRASE}>
          {preset ? rangeText.toLowerCase() : rangeText}
        </button>
        {', '}
        {failed > 0 ? (
          <button
            type="button"
            aria-pressed={errorsOnly}
            onClick={onErrorsToggle}
            className={cn(
              PHRASE,
              'decoration-[color-mix(in_srgb,var(--color-danger-solid)_45%,transparent)]',
              errorsOnly
                ? 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[var(--es-selected-shadow)] px-1'
                : 'text-danger hover:text-danger',
            )}
          >
            {n(failed)} failed
          </button>
        ) : (
          <span>none failed</span>
        )}
        {p50 !== null && (
          <>
            {', p50 '}
            <span className="font-medium text-brand-main-200">{ms(p50)}</span>
          </>
        )}
        {estimatedCost && (
          <>
            {', '}
            <span className="font-medium text-brand-main-200">{estimatedCost}</span>
          </>
        )}
        {' · '}
        <button
          type="button"
          onClick={onLiveToggle}
          className={cn(
            PHRASE,
            isLive &&
              'text-brand-main-50 decoration-[var(--es-edge-strong)] hover:decoration-current',
          )}
        >
          {isLive ? 'streaming live' : 'paused'}
        </button>
      </p>
      <span className="ml-auto flex shrink-0 items-center gap-3">
        {errorsOnly && !onClearFilters && (
          <button type="button" onClick={onErrorsToggle} className={PHRASE}>
            Show all
          </button>
        )}
        {onClearFilters && filterCount > 0 && (
          <button type="button" onClick={onClearFilters} className={PHRASE}>
            Clear filters
          </button>
        )}
        {partial && onLoadMore && (
          <button type="button" onClick={onLoadMore} disabled={isFetchingMore} className={cn(PHRASE, 'disabled:opacity-50')}>
            {isFetchingMore ? 'Loading…' : 'Load older'}
          </button>
        )}
      </span>
    </div>
  )
}
