import { useEffect, useRef, useState } from 'react'
import dayjs from 'dayjs'
import { ui } from '@everstack/ui'
import { RefreshCw, Search, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { RANGE_PRESETS } from '@/components/observability/metrics/time-window'
import { FilterSelect } from '@/components/observability/metrics/metrics-toolbar'
import { formatCount } from '@/components/observability/metrics/format'
import { categoryLabel, signalMeta } from '@/components/observability/issue-status-badge'
import {
  ASSIGNEE_ME,
  ASSIGNEE_UNASSIGNED,
  CATEGORY_KEYS,
  SORT_KEYS,
  SORT_LABELS,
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

const {
  Button,
  DateTimePicker,
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Tabs,
  TabsList,
  TabsTrigger,
} = ui

// Same control and tab styling as the Metrics toolbar, so the observability
// pages read as one set.
const CONTROL = 'h-8 border-brand-main-600 bg-brand-main-800/50 text-sm text-white light:text-brand-main-50'
const SET_CHIP = 'border-brand-secondary-500/40 bg-brand-secondary-600/20 text-brand-secondary-300'
const TAB_TRIGGER =
  'relative flex items-center gap-2 py-1 text-brand-secondary-100 transition-colors hover:text-white light:hover:text-brand-main-50 data-[state=active]:border-brand-secondary-500/30 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300'

/** Range presets, a custom window and Refresh: the Metrics time controls. */
export function IssuesRangeControls({
  range,
  from,
  to,
  lastUpdatedAt,
  onRangeChange,
  onCustomRangeChange,
  onRefresh,
}: {
  range: string
  from?: string
  to?: string
  lastUpdatedAt?: number
  onRangeChange: (range: string) => void
  onCustomRangeChange: (range: { start: Date; end: Date }) => void
  onRefresh: () => void
}) {
  const [open, setOpen] = useState(false)
  const custom = from && to ? { start: new Date(from), end: new Date(to) } : null
  const customLabel = custom
    ? `${dayjs(custom.start).format('MMM D, HH:mm')} - ${dayjs(custom.end).format('MMM D, HH:mm')}`
    : 'Select dates'
  return (
    <div className="flex shrink-0 items-center gap-2">
      <Popover open={open} onOpenChange={setOpen}>
        <Select
          value={range}
          onValueChange={(value) => {
            // As on Metrics: "custom" turns the trigger into the picker's
            // anchor, and the preset window holds until dates are picked.
            if (value === 'custom') setOpen(true)
            onRangeChange(value)
          }}
        >
          {range === 'custom' ? (
            <PopoverTrigger asChild>
              <SelectTrigger className={cn(CONTROL, 'w-auto [&>div]:gap-2')}>
                <SelectValue>{customLabel}</SelectValue>
              </SelectTrigger>
            </PopoverTrigger>
          ) : (
            <SelectTrigger className={cn(CONTROL, 'w-auto [&>div]:gap-2')} aria-label="Time range">
              <SelectValue />
            </SelectTrigger>
          )}
          <SelectContent className="border-brand-main-600 bg-brand-main-900">
            {RANGE_PRESETS.map((p) => (
              <SelectItem key={p.key} value={p.key}>
                {p.label}
              </SelectItem>
            ))}
            <SelectItem
              value="custom"
              onPointerDown={() => {
                if (range === 'custom') setTimeout(() => setOpen(true), 0)
              }}
            >
              Custom
            </SelectItem>
          </SelectContent>
        </Select>
        <PopoverContent className="w-auto rounded p-0" align="end" side="bottom">
          <DateTimePicker
            dateRange={custom}
            onDateRangeChange={(r: { start: Date; end: Date }) => {
              onCustomRangeChange(r)
              setOpen(false)
            }}
            onOpenChange={setOpen}
          />
        </PopoverContent>
      </Popover>
      <Button
        variant="outline"
        className="h-8 w-8"
        onClick={onRefresh}
        aria-label="Refresh"
        title={`Last updated ${lastUpdatedAt ? new Date(lastUpdatedAt).toLocaleTimeString() : 'never'}`}
      >
        <RefreshCw className="size-3.5" />
      </Button>
    </div>
  )
}

/** Status tabs with the window's count per status. */
export function IssuesStatusTabs({
  status,
  counts,
  truncated,
  onChange,
}: {
  status: StatusTab
  counts?: StatusCounts
  truncated: boolean
  onChange: (status: StatusTab) => void
}) {
  return (
    <Tabs value={status} onValueChange={(v) => onChange(v as StatusTab)} className="w-auto">
      <TabsList className="h-auto w-fit gap-1 rounded border border-brand-main-600 bg-brand-main-800/50 p-1">
        {STATUS_TABS.map((tab) => (
          <TabsTrigger key={tab} value={tab} className={TAB_TRIGGER}>
            {STATUS_TAB_LABELS[tab]}
            {counts && (
              <span className="font-mono text-[11px] text-white/45 light:text-black/45">
                {formatTotal(statusTabCount(counts, tab), truncated)}
              </span>
            )}
          </TabsTrigger>
        ))}
      </TabsList>
    </Tabs>
  )
}

/** Search over issue titles and signatures, written to the URL after a pause. */
export function IssuesSearchInput({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  const [draft, setDraft] = useState(value)
  const last = useRef(value)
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
  return (
    <div className="relative w-full max-w-sm">
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-white/35 light:text-black/35" />
      <Input
        value={draft}
        onChange={(e: React.ChangeEvent<HTMLInputElement>) => setDraft(e.target.value)}
        placeholder="Search issues by message"
        aria-label="Search issues"
        className={cn(CONTROL, 'w-full pr-8 pl-8')}
      />
      {draft && (
        <button
          type="button"
          aria-label="Clear search"
          onClick={() => setDraft('')}
          className="absolute top-1/2 right-2 -translate-y-1/2 text-white/40 hover:text-white/80 light:text-black/40 light:hover:text-black/80"
        >
          <X className="size-3.5" />
        </button>
      )}
    </div>
  )
}

/** List order. */
export function IssuesSortSelect({ value, onChange }: { value: SortKey; onChange: (sort: SortKey) => void }) {
  return (
    <Select value={value} onValueChange={(v) => onChange(v as SortKey)}>
      <SelectTrigger className={cn(CONTROL, 'w-auto [&>div]:gap-2')} aria-label="Sort issues">
        <span className="text-white/45 light:text-black/45">Sort</span>
        <SelectValue />
      </SelectTrigger>
      <SelectContent className="border-brand-main-600 bg-brand-main-900">
        {SORT_KEYS.map((k) => (
          <SelectItem key={k} value={k}>
            {SORT_LABELS[k]}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

const CATEGORY_OPTIONS = Object.keys(CATEGORY_KEYS) as CategoryKey[]

/**
 * Category, provider, environment, assignee and label filters, as Metrics
 * filter chips: one value per dimension, and a set chip clears with its own
 * button. Environment and provider options come from the window's issues;
 * labels from the workspace.
 */
export function IssuesFilters({
  search,
  environments,
  providers,
  labels = [],
  canFilterMine,
  onChange,
}: {
  search: Pick<IssuesContext, 'category' | 'provider' | 'env' | 'assignee' | 'label'>
  environments: readonly string[]
  providers: readonly string[]
  /** The workspace's labels, most used first. */
  labels?: readonly string[]
  /** "Assigned to me" needs the signed-in user's email. */
  canFilterMine: boolean
  onChange: (patch: Partial<IssuesContext>) => void
}) {
  // A value set by a link but not seen in this window stays selectable, so
  // the chip still reads it and can be cleared.
  const withCurrent = (opts: readonly string[], current?: string) =>
    current && !opts.includes(current) ? [current, ...opts] : opts
  const assigneeOptions = [
    ...(canFilterMine || search.assignee === ASSIGNEE_ME ? [ASSIGNEE_ME] : []),
    ASSIGNEE_UNASSIGNED,
    ...(search.assignee && search.assignee !== ASSIGNEE_ME && search.assignee !== ASSIGNEE_UNASSIGNED ? [search.assignee] : []),
  ]
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      <FilterSelect
        value={search.category ?? 'all'}
        allLabel="All categories"
        options={CATEGORY_OPTIONS}
        optionLabel={(k) => categoryLabel(CATEGORY_KEYS[k as CategoryKey])}
        onChange={(v) => onChange({ category: v === 'all' ? undefined : (v as CategoryKey) })}
      />
      <FilterSelect
        value={search.provider ?? 'all'}
        allLabel="All providers"
        options={withCurrent(providers, search.provider)}
        onChange={(v) => onChange({ provider: v === 'all' ? undefined : v })}
      />
      {(environments.length > 0 || search.env) && (
        <FilterSelect
          value={search.env ?? 'all'}
          allLabel="All envs"
          options={withCurrent(environments, search.env)}
          onChange={(v) => onChange({ env: v === 'all' ? undefined : v })}
        />
      )}
      <FilterSelect
        value={search.assignee ?? 'all'}
        allLabel="Any assignee"
        options={assigneeOptions}
        optionLabel={(v) => (v === ASSIGNEE_ME ? 'Assigned to me' : v === ASSIGNEE_UNASSIGNED ? 'Unassigned' : v)}
        onChange={(v) => onChange({ assignee: v === 'all' ? undefined : v })}
      />
      {(labels.length > 0 || search.label) && (
        <FilterSelect
          value={search.label ?? 'all'}
          allLabel="Any label"
          options={withCurrent(labels, search.label)}
          onChange={(v) => onChange({ label: v === 'all' ? undefined : v })}
        />
      )}
    </div>
  )
}

type SummaryTile = {
  key: string
  label: string
  value: string
  dot?: string
  hint: string
  active: boolean
  onClick: () => void
}

/**
 * The summary strip: what needs attention in this window, over every issue
 * matching the filters (not just the page). New, Regressed and Spiking each
 * toggle a filter; Users affected switches the order to most users.
 */
export function IssuesSummaryStrip({
  summary,
  usersUnavailable,
  regressed,
  truncated,
  signal,
  status,
  previousComplete,
  onSignal,
  onStatus,
  onSort,
}: {
  summary?: { new: number; spiking: number; usersAffected: bigint | number }
  /** Users could not be counted: the tile says so instead of showing 0. */
  usersUnavailable?: boolean
  regressed?: number
  truncated: boolean
  signal?: SignalKey
  status: StatusTab
  /** Spikes need a full previous window; without one the tile says so. */
  previousComplete: boolean
  onSignal: (signal: SignalKey | undefined) => void
  onStatus: (status: StatusTab) => void
  onSort: (sort: SortKey) => void
}) {
  const n = (v: number | undefined) => (summary ? formatTotal(v ?? 0, truncated) : '-')
  const tiles: SummaryTile[] = [
    {
      key: 'new',
      label: 'New',
      value: n(summary?.new),
      dot: signalMeta('new').dot,
      hint: signalMeta('new').hint,
      active: signal === 'new',
      onClick: () => onSignal(signal === 'new' ? undefined : 'new'),
    },
    {
      key: 'regressed',
      label: 'Regressed',
      value: summary ? formatTotal(regressed ?? 0, truncated) : '-',
      dot: signalMeta('regressed').dot,
      hint: signalMeta('regressed').hint,
      active: status === 'regressed',
      onClick: () => onStatus(status === 'regressed' ? 'unresolved' : 'regressed'),
    },
    {
      key: 'spiking',
      label: 'Spiking',
      value: previousComplete ? n(summary?.spiking) : '-',
      dot: signalMeta('spiking').dot,
      hint: previousComplete
        ? signalMeta('spiking').hint
        : 'The previous window of this length is older than the 30 days kept, so spikes cannot be told.',
      active: signal === 'spiking',
      onClick: () => onSignal(signal === 'spiking' ? undefined : 'spiking'),
    },
    {
      key: 'users',
      label: 'Users affected',
      value: !summary
        ? '-'
        : usersUnavailable
          ? 'unavailable'
          : formatCount(Number(summary.usersAffected)),
      hint: usersUnavailable
        ? 'Users could not be counted for this window. Events and the rest of the list are unaffected.'
        : 'Distinct end users (user id on the trace) across the failing traces of these issues. Click to sort by users.',
      // Sorting is not a filter, so this tile never reads as a set chip.
      active: false,
      onClick: () => onSort('users'),
    },
  ]
  return (
    <div className="flex flex-wrap items-stretch gap-2" role="group" aria-label="Issue summary">
      {tiles.map((t) => (
        <button
          key={t.key}
          type="button"
          title={t.hint}
          aria-pressed={t.active}
          onClick={t.onClick}
          className={cn(
            'flex min-w-[112px] flex-col items-start gap-0.5 rounded border px-3 py-1.5 text-left transition-colors',
            t.active
              ? SET_CHIP
              : 'border-brand-main-700 bg-brand-main-800/30 hover:border-brand-main-600 hover:bg-brand-main-800/60',
          )}
        >
          <span className="flex items-center gap-1.5 text-[11px] text-white/50 light:text-black/50">
            {t.dot && <span className={cn('size-1.5 rounded-full', t.dot)} aria-hidden />}
            {t.label}
          </span>
          <span className="font-mono text-base font-semibold leading-tight text-white/90 light:text-black/85">{t.value}</span>
        </button>
      ))}
    </div>
  )
}
