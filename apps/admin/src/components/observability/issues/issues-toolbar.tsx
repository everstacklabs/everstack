/**
 * The Issues controls. View controls (refresh, time range, Connect SDK, copy
 * link) sit at the right end of the product tabs, as on Logs and Traces. The
 * list's own controls sit in its header: search, one filter button, the
 * status tabs and the sort.
 */
import { useEffect, useRef, useState, type ReactNode } from 'react'
import dayjs from 'dayjs'
import { ui } from '@everstack/ui'
import { ArrowDown, Check, ChevronDown, Link as LinkIcon, RefreshCw, Search, SlidersHorizontal, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { RANGE_PRESETS, type RangeKey, type RangePreset } from '@/components/observability/metrics/time-window'
import { QUIET_ICON_BUTTON } from '@/components/traces/saved-views'
import { categoryLabel } from '@/components/observability/issue-status-badge'
import { IssueConnectSheet } from '@/components/observability/issue-connect-sheet'
import {
  ASSIGNEE_ME,
  ASSIGNEE_UNASSIGNED,
  CATEGORY_KEYS,
  CLEARED_FILTERS,
  SORT_KEYS,
  SORT_LABELS,
  SORT_SHORT_LABELS,
  STATUS_TABS,
  STATUS_TAB_LABELS,
  formatTotal,
  statusTabCount,
  type CategoryKey,
  type IssuesContext,
  type SignalKey,
  type SortKey,
  type StatusCounts,
  type StatusTab,
} from './model'
import { QUIET_LINK, TextTabs } from './pane-ui'
import { shortcutBlocked } from './shortcuts'

const {
  DateTimePicker,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tooltip,
} = ui

// ─── View controls (the product tabs' trailing slot) ─────────────────

const RANGE_WORDS: Record<RangePreset, string> = {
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

function rangeText(range: RangeKey, from?: string, to?: string): string {
  if (range !== 'custom') return RANGE_WORDS[range]
  if (!from || !to) return 'Custom range'
  const a = dayjs(from)
  const b = dayjs(to)
  return `${a.format('MMM D, HH:mm')} – ${b.format(a.isSame(b, 'day') ? 'HH:mm' : 'MMM D, HH:mm')}`
}

function CopyLinkButton() {
  const [copied, setCopied] = useState(false)
  const copy = () => {
    navigator.clipboard.writeText(window.location.href).then(
      () => {
        setCopied(true)
        window.setTimeout(() => setCopied(false), 1500)
      },
      () => setCopied(false),
    )
  }
  return (
    <Tooltip content={copied ? 'Copied' : 'Copy link'}>
      <button type="button" aria-label="Copy link" onClick={copy} className={QUIET_ICON_BUTTON}>
        {copied ? <Check className="size-3.5 text-success" /> : <LinkIcon className="size-3.5" />}
      </button>
    </Tooltip>
  )
}

/**
 * Refresh, the time range, Connect SDK and copy link, drawn in the tab row
 * (wrap in PageTabsTrailing). The list and the full-page issue share it, so
 * the window reads the same on both.
 */
export function IssuesViewControls({
  range,
  from,
  to,
  isFetching,
  onRangeChange,
  onCustomRangeChange,
  onRefresh,
}: {
  range: RangeKey
  from?: string
  to?: string
  isFetching?: boolean
  onRangeChange: (range: RangePreset) => void
  onCustomRangeChange: (range: { start: Date; end: Date }) => void
  onRefresh: () => void
}) {
  const [open, setOpen] = useState(false)
  const custom = range === 'custom' && from && to ? { start: new Date(from), end: new Date(to) } : null
  return (
    <>
      <Tooltip content="Refresh">
        <button type="button" aria-label="Refresh" onClick={onRefresh} className={QUIET_ICON_BUTTON}>
          <RefreshCw className={cn('size-3.5', isFetching && 'animate-spin')} />
        </button>
      </Tooltip>

      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label="Time range"
            className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md bg-[var(--es-control-bg)] pr-2 pl-2.5 text-sm tabular-nums text-brand-main-50 shadow-[0_0_0_0.5px_var(--es-edge-strong)] outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-press)]"
          >
            <span className="whitespace-nowrap">{rangeText(range, from, to)}</span>
            <ChevronDown className="size-3.5 text-brand-main-400" aria-hidden />
          </button>
        </PopoverTrigger>
        <PopoverContent align="end" sideOffset={6} className="w-auto max-w-[calc(100vw-2rem)] p-0">
          <DateTimePicker
            dateRange={custom}
            onDateRangeChange={(r: { start: Date; end: Date }) => {
              onCustomRangeChange(r)
              setOpen(false)
            }}
            onOpenChange={setOpen}
            presets={RANGE_PRESETS.map((p) => ({
              label: RANGE_WORDS[p.key],
              active: p.key === range,
              onSelect: () => {
                onRangeChange(p.key)
                setOpen(false)
              },
            }))}
          />
        </PopoverContent>
      </Popover>

      <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-[var(--es-edge-strong)]" />

      <IssueConnectSheet variant="icon" />
      <CopyLinkButton />
    </>
  )
}

// ─── The list header ─────────────────────────────────────────────────

/**
 * Search over issue titles and signatures, written to the URL after a pause.
 * "/" focuses it from anywhere on the page. `trailing` is the filter button.
 */
export function IssuesSearchInput({
  value,
  onChange,
  trailing,
}: {
  value: string
  onChange: (value: string) => void
  trailing?: ReactNode
}) {
  const [draft, setDraft] = useState(value)
  const last = useRef(value)
  const input = useRef<HTMLInputElement>(null)
  // Follow the URL when it changes elsewhere (Back, Clear filters).
  useEffect(() => {
    if (value !== last.current) {
      last.current = value
      setDraft(value)
    }
  }, [value])
  useEffect(() => {
    if (draft === last.current) return
    const id = window.setTimeout(() => {
      last.current = draft
      onChange(draft)
    }, 300)
    return () => window.clearTimeout(id)
  }, [draft, onChange])
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      // The same guard as j / k / Esc: an open Filters popover, a sheet or a
      // confirm dialog keeps its focus.
      if (e.key !== '/' || shortcutBlocked(e)) return
      e.preventDefault()
      input.current?.focus()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
  return (
    <div className="group flex h-8 items-center gap-2 rounded-md pr-1 pl-2.5 text-brand-main-450 transition-colors focus-within:bg-[var(--es-hover)] hover:bg-[var(--es-hover)]">
      <Search className="size-3.5 shrink-0" aria-hidden />
      <input
        ref={input}
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          // Esc leaves the field. The page's own Esc (close the open issue)
          // ignores keys typed in a field, so this never closes it.
          if (e.key === 'Escape') e.currentTarget.blur()
        }}
        placeholder="Search issues"
        aria-label="Search issues"
        className="h-full min-w-0 flex-1 bg-transparent text-[13px] text-brand-main-50 outline-none placeholder:text-brand-main-450"
      />
      {draft ? (
        <button
          type="button"
          aria-label="Clear search"
          onClick={() => {
            setDraft('')
            input.current?.focus()
          }}
          className={cn(QUIET_ICON_BUTTON, 'size-6')}
        >
          <X className="size-3.5" />
        </button>
      ) : (
        <kbd className="rounded px-1.5 py-px font-mono text-[10.5px] text-brand-main-450 shadow-[0_0_0_0.5px_var(--es-edge-strong)] group-focus-within:hidden">/</kbd>
      )}
      {trailing}
    </div>
  )
}

/**
 * Status as quiet text tabs. The open tab always shows its count. With room
 * (the full-width list) every tab shows its own; beside an open issue only
 * the open tab is counted, so the row fits the column.
 */
export function IssuesStatusTabs({
  status,
  counts,
  truncated,
  allCounts,
  onChange,
}: {
  status: StatusTab
  counts?: StatusCounts
  truncated: boolean
  /** Show every tab's count, not only the open one's. */
  allCounts?: boolean
  onChange: (status: StatusTab) => void
}) {
  return (
    <TextTabs
      label="Status"
      className={cn('min-w-0 overflow-x-auto scrollbar-hide', !allCounts && 'gap-0')}
      tabClassName={cn('h-[26px] text-[12.5px] focus-visible:ring-inset', !allCounts && 'px-1.5')}
      value={status}
      onChange={onChange}
      tabs={STATUS_TABS.map((tab) => ({
        key: tab,
        label: (
          <>
            {STATUS_TAB_LABELS[tab]}
            {!!counts && (allCounts || tab === status) && (
              <span className={cn('font-mono text-[11px]', tab === status ? 'text-brand-main-200' : 'text-brand-main-450')}>
                {formatTotal(statusTabCount(counts, tab), truncated)}
              </span>
            )}
          </>
        ),
      }))}
    />
  )
}

/** The list order. Its label heads the number column it sits above. */
export function IssuesSortMenu({ value, onChange }: { value: SortKey; onChange: (sort: SortKey) => void }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label="Sort issues"
          className="inline-flex h-[26px] shrink-0 items-center gap-1 rounded-md pr-1.5 pl-2 text-xs text-brand-main-450 outline-none transition-colors hover:text-brand-main-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:text-brand-main-50"
        >
          {SORT_SHORT_LABELS[value]}
          <ArrowDown className="size-3" aria-hidden />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" sideOffset={6} className="min-w-40">
        <DropdownMenuRadioGroup value={value} onValueChange={(v) => onChange(v as SortKey)}>
          {SORT_KEYS.map((k) => (
            <DropdownMenuRadioItem key={k} value={k}>
              {SORT_LABELS[k]}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

// ─── Filters ─────────────────────────────────────────────────────────

const CATEGORY_OPTIONS = Object.keys(CATEGORY_KEYS) as CategoryKey[]

export type IssueFilterSearch = Pick<IssuesContext, 'category' | 'provider' | 'env' | 'assignee' | 'label' | 'signal'>

/** How many of the menu's filters are set. Search is not one of them. */
export function activeFilterCount(s: IssueFilterSearch): number {
  return [s.signal, s.category, s.provider, s.env, s.assignee, s.label].filter(Boolean).length
}

/** A ghost select trigger: the value as text, a face only on hover and focus. */
const GHOST_SELECT =
  // The shared trigger is a bordered field; important overrides strip it to text.
  '-ml-2 !h-[29px] w-[calc(100%+0.5rem)] min-w-0 rounded-md !border-0 !bg-transparent px-2 text-[13px] !shadow-none transition-colors hover:!bg-[var(--es-hover)] focus-visible:!bg-[var(--es-hover)] data-[state=open]:!bg-[var(--es-hover)] [&>div]:min-w-0 [&>div]:justify-start [&>div]:gap-1.5 [&_[data-slot=select-value]]:truncate [&_svg]:!size-3 [&_svg]:opacity-0 hover:[&_svg]:opacity-60 focus-visible:[&_svg]:opacity-60 data-[state=open]:[&_svg]:opacity-60'

/** One filter as a label and its value, set like a row of the pane's Details. */
function FilterRow({
  label,
  value,
  anyLabel,
  options,
  optionLabel = (v) => v,
  onChange,
}: {
  label: string
  value: string | undefined
  anyLabel: string
  options: readonly string[]
  optionLabel?: (value: string) => string
  onChange: (value: string | undefined) => void
}) {
  return (
    <>
      <span className="text-[13px] leading-[29px] text-brand-main-450">{label}</span>
      <Select value={value ?? 'all'} onValueChange={(v) => onChange(v === 'all' ? undefined : v)}>
        <SelectTrigger aria-label={label} className={cn(GHOST_SELECT, value ? 'text-brand-main-50' : 'text-brand-main-400')}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="all">{anyLabel}</SelectItem>
          {options.map((opt) => (
            <SelectItem key={opt} value={opt}>
              {optionLabel(opt)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </>
  )
}

/**
 * Signal, category, provider, environment, assignee and label: one value
 * per dimension. Environment and provider options come from the window's
 * issues; labels from the workspace.
 */
export function IssuesFilters({
  search,
  environments,
  providers,
  labels = [],
  canFilterMine,
  summary,
  spikesKnown,
  onChange,
}: {
  search: IssueFilterSearch
  environments: readonly string[]
  providers: readonly string[]
  /** The workspace's labels, most used first. */
  labels?: readonly string[]
  /** "Assigned to me" needs the signed-in user's email. */
  canFilterMine: boolean
  /** How many issues in the window are new or spiking, shown beside the option. */
  summary?: { new: number; spiking: number }
  /** Spikes need a full previous window; without one the option says so. */
  spikesKnown: boolean
  onChange: (patch: Partial<IssuesContext>) => void
}) {
  // A value set by a link but not seen in this window stays selectable, so
  // the field still reads it and can be cleared.
  const withCurrent = (opts: readonly string[], current?: string) =>
    current && !opts.includes(current) ? [current, ...opts] : opts
  const assigneeOptions = [
    ...(canFilterMine || search.assignee === ASSIGNEE_ME ? [ASSIGNEE_ME] : []),
    ASSIGNEE_UNASSIGNED,
    ...(search.assignee && search.assignee !== ASSIGNEE_ME && search.assignee !== ASSIGNEE_UNASSIGNED ? [search.assignee] : []),
  ]
  const signalLabel = (v: string) => {
    if (v === 'new') return summary ? `New (${summary.new.toLocaleString('en-US')})` : 'New'
    if (!spikesKnown) return 'Spiking (no earlier window to compare)'
    return summary ? `Spiking (${summary.spiking.toLocaleString('en-US')})` : 'Spiking'
  }
  return (
    <div className="grid grid-cols-[100px_minmax(0,1fr)] items-center gap-x-3 gap-y-0.5">
      <FilterRow
        label="Signal"
        value={search.signal}
        anyLabel="Any signal"
        options={['new', 'spiking']}
        optionLabel={signalLabel}
        onChange={(v) => onChange({ signal: v as SignalKey | undefined })}
      />
      <FilterRow
        label="Category"
        value={search.category}
        anyLabel="Any category"
        options={CATEGORY_OPTIONS}
        optionLabel={(k) => categoryLabel(CATEGORY_KEYS[k as CategoryKey])}
        onChange={(v) => onChange({ category: v as CategoryKey | undefined })}
      />
      <FilterRow
        label="Provider"
        value={search.provider}
        anyLabel="Any provider"
        options={withCurrent(providers, search.provider)}
        onChange={(v) => onChange({ provider: v })}
      />
      {(environments.length > 0 || search.env) && (
        <FilterRow
          label="Environment"
          value={search.env}
          anyLabel="Any environment"
          options={withCurrent(environments, search.env)}
          onChange={(v) => onChange({ env: v })}
        />
      )}
      <FilterRow
        label="Assignee"
        value={search.assignee}
        anyLabel="Anyone"
        options={assigneeOptions}
        optionLabel={(v) => (v === ASSIGNEE_ME ? 'Assigned to me' : v === ASSIGNEE_UNASSIGNED ? 'Unassigned' : v)}
        onChange={(v) => onChange({ assignee: v })}
      />
      {(labels.length > 0 || search.label) && (
        <FilterRow
          label="Label"
          value={search.label}
          anyLabel="Any label"
          options={withCurrent(labels, search.label)}
          onChange={(v) => onChange({ label: v })}
        />
      )}
    </div>
  )
}

/** The one filter button of the list header, and the menu behind it. */
export function IssuesFilterMenu({
  search,
  onChange,
  ...filters
}: Omit<Parameters<typeof IssuesFilters>[0], 'search'> & { search: IssueFilterSearch & Pick<IssuesContext, 'q'> }) {
  const count = activeFilterCount(search)
  return (
    <Popover>
      <Tooltip content={count > 0 ? `Filters (${count} on)` : 'Filter'}>
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label="Filter issues"
            className={
              count > 0
                ? 'inline-flex h-[26px] shrink-0 items-center gap-1 rounded-md bg-[var(--es-press)] px-1.5 text-brand-main-50 outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'
                : cn(QUIET_ICON_BUTTON, 'size-[26px]')
            }
          >
            <SlidersHorizontal className="size-3.5" />
            {count > 0 && <span className="font-mono text-[11px]">{count}</span>}
          </button>
        </PopoverTrigger>
      </Tooltip>
      <PopoverContent align="end" sideOffset={8} aria-label="Filters" className="w-[300px] px-4 py-2.5">
        <IssuesFilters search={search} onChange={onChange} {...filters} />
        {(count > 0 || !!search.q) && (
          <div className="mt-1.5 pt-1 pb-0.5">
            <button type="button" className={QUIET_LINK} onClick={() => onChange(CLEARED_FILTERS)}>
              {search.q ? 'Clear filters and search' : 'Clear filters'}
            </button>
          </div>
        )}
      </PopoverContent>
    </Popover>
  )
}
