import { PageSummary } from '@/components/layout/shell/page-summary'
import { replayMask } from '@/lib/replay-privacy'
/**
 * The Sessions and Users lists put search and the time window at the
 * right of the product tabs, with the count at the list inset below.
 * Both are what the list API honours (an id search and an activity window);
 * nothing else is offered.
 */
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { ObservabilityTimeControls } from './time-scope'
import { DEFAULT_RANGE, RANGE_KEYS, type RangeKey } from './metrics/time-window'

const { TooltipProvider } = ui

export const identityListSearchSchema = z.object({
  q: z.string().optional(),
  range: z.enum(RANGE_KEYS).optional().default(DEFAULT_RANGE).catch(DEFAULT_RANGE),
  from: z.string().optional(),
  to: z.string().optional(),
})
export type IdentityListSearch = z.infer<typeof identityListSearchSchema>

/** Only the window is remembered; a search is a one-off. */
export const IDENTITY_LIST_MEMORY_KEYS = ['range'] as const

export function IdentityListToolbar({
  search,
  onChange,
  count,
  searchLabel,
  searchPlaceholder,
  canSearch,
  updatedAt,
  isFetching,
  onRefresh,
}: {
  search: IdentityListSearch
  onChange: (patch: Partial<IdentityListSearch>) => void
  /** "12 of 40 sessions". */
  count: string | undefined
  searchLabel: string
  searchPlaceholder: string
  /** Hide the search over an empty list (unless a search made it empty). */
  canSearch: boolean
  updatedAt?: number
  isFetching?: boolean
  onRefresh: () => void
}) {
  return (
    <>
      <PageTabsTrailing>
        <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
          {(count !== undefined || !!search.q) && (
            <>
              {(canSearch || !!search.q) &&
                (searchLabel === 'Search sessions' ? (
                  <ToolbarSearch
                    compact
                    label="Search sessions"
                    placeholder={searchPlaceholder}
                    value={search.q ?? ''}
                    onChange={(q) => onChange({ q: q || undefined })}
                  />
                ) : (
                  <ToolbarSearch
                    compact
                    label="Search users"
                    placeholder={searchPlaceholder}
                    value={search.q ?? ''}
                    onChange={(q) => onChange({ q: q || undefined })}
                  />
                ))}

            </>
          )}
          <TooltipProvider>
            <ObservabilityTimeControls
              range={search.range as RangeKey}
              from={search.from}
              to={search.to}
              onRangeChange={(range) => onChange({ range, from: undefined, to: undefined })}
              onCustomRangeChange={(r) =>
                onChange({ range: 'custom', from: r.start.toISOString(), to: r.end.toISOString() })
              }
              updatedAt={updatedAt}
              isFetching={isFetching}
              onRefresh={onRefresh}
            />
          </TooltipProvider>
        </div>
      </PageTabsTrailing>
      {count !== undefined && (
        <PageSummary className="es-rule-b"><span aria-live="polite">Showing <strong>{count}</strong> in this time range.</span></PageSummary>
      )}
    </>
  )
}
