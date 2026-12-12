/**
 * The Issues controls. View controls (refresh, time range, Connect SDK, copy
 * link) sit at the right end of the product tabs, as on Logs and Traces. The
 * list's own controls are the page's toolbar row: the status tabs as its
 * views, then search, the one Filter button and the sort. Set filters show
 * as chips under the row.
 */
import { useEffect, useRef, useState, type ReactNode } from 'react'
import dayjs from 'dayjs'
import { ui } from '@everstack/ui'
import { ArrowDownWideNarrow, Check, ChevronDown, Link as LinkIcon, RefreshCw, Search, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { RANGE_PRESETS, type RangeKey, type RangePreset } from '@/components/observability/metrics/time-window'
import { QUIET_BUTTON, QuietIconButton, type FilterDimension } from '@/components/layout/shell/toolbar-controls'
import { categoryLabel } from '@/components/observability/issue-status-badge'
import { IssueConnectSheet } from '@/components/observability/issue-connect-sheet'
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
import { TextTabs } from './pane-ui'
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
    <QuietIconButton
      label="Copy link"
      tooltip={copied ? 'Copied' : 'Copy link'}
      onClick={copy}
      icon={copied ? <Check className="size-3.5 text-success" /> : <LinkIcon className="size-3.5" />}
    />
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
      <QuietIconButton
        label="Refresh"
        onClick={onRefresh}
        icon={<RefreshCw className={cn('size-3.5', isFetching && 'animate-spin')} />}
      />

      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label="Time range"
            className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md bg-[var(--es-control-bg)] pr-2 pl-2.5 max-sm:w-7 max-sm:justify-center max-sm:px-0 text-sm tabular-nums text-brand-main-50 shadow-[0_0_0_0.5px_var(--es-edge-strong)] outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-press)]"
          >
            <span className="whitespace-nowrap max-sm:sr-only">{rangeText(range, from, to)}</span>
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
    <div className="group relative flex h-7 w-44 min-w-0 items-center gap-2 rounded-md bg-[var(--es-hover)] pr-0.5 pl-2 max-xl:w-36 max-lg:w-7 max-lg:focus-within:w-28 max-lg:has-[button]:w-28 text-brand-main-450 transition-colors focus-within:bg-[var(--es-hover)] hover:bg-[var(--es-hover)]">
      <Search className="size-3.5 shrink-0 pointer-events-none max-lg:absolute max-lg:left-2" aria-hidden />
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
        className="h-full min-w-0 flex-1 bg-transparent text-[13px] text-brand-main-50 outline-none placeholder:text-brand-main-200 max-lg:-ml-2 max-lg:pl-7 max-lg:cursor-pointer max-lg:focus:cursor-text"
      />
      {draft ? (
        <QuietIconButton
          label="Clear search"
          onClick={() => {
            setDraft('')
            input.current?.focus()
          }}
          className="size-6"
          icon={<X className="size-3.5" />}
        />
      ) : (
        <kbd className="rounded px-1.5 py-px font-mono text-[10.5px] text-brand-main-450 shadow-[0_0_0_0.5px_var(--es-edge-strong)] group-focus-within:hidden max-lg:hidden">/</kbd>
      )}
      {trailing}
    </div>
  )
}

/** Status as the page's views, each with its count. */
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
    <TextTabs
      label="Status"
      value={status}
      onChange={onChange}
      tabs={STATUS_TABS.map((tab) => ({
        key: tab,
        label: (
          <>
            {STATUS_TAB_LABELS[tab]}
            {!!counts && (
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

/** The list order, as a quiet control in the toolbar row. */
export function IssuesSortMenu({ value, onChange }: { value: SortKey; onChange: (sort: SortKey) => void }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" aria-label="Sort issues" className={QUIET_BUTTON}>
          <ArrowDownWideNarrow aria-hidden />
          <span className="max-xl:sr-only">{SORT_LABELS[value]}</span>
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

/**
 * Signal, category, provider, environment, assignee and label as the
 * shared Filter menu's dimensions: one value each. Environment and provider
 * options come from the window's issues, labels from the workspace; a value
 * set by a link but not seen in this window stays listed, so its chip reads
 * and clears.
 */
export function issueFilterDimensions({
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
  /** How many issues in the window are new or spiking. */
  summary?: { new: number; spiking: number }
  /** Spikes need a full previous window; without one the option says so. */
  spikesKnown: boolean
  onChange: (patch: Partial<IssuesContext>) => void
}): FilterDimension[] {
  const withCurrent = (opts: readonly string[], current?: string) =>
    current && !opts.includes(current) ? [current, ...opts] : opts
  const plainOptions = (opts: readonly string[]) => opts.map((value) => ({ value, label: value }))
  const assigneeOptions = [
    ...(canFilterMine || search.assignee === ASSIGNEE_ME ? [{ value: ASSIGNEE_ME, label: 'Assigned to me' }] : []),
    { value: ASSIGNEE_UNASSIGNED, label: 'Unassigned' },
    ...(search.assignee && search.assignee !== ASSIGNEE_ME && search.assignee !== ASSIGNEE_UNASSIGNED
      ? [{ value: search.assignee, label: search.assignee }]
      : []),
  ]
  const dimensions: FilterDimension[] = [
    {
      key: 'signal',
      label: 'Signal',
      value: search.signal,
      options: [
        { value: 'new', label: 'New', count: summary?.new },
        spikesKnown
          ? { value: 'spiking', label: 'Spiking', count: summary?.spiking }
          : { value: 'spiking', label: 'Spiking (no earlier window to compare)' },
      ],
      onChange: (v) => onChange({ signal: v as SignalKey | undefined }),
    },
    {
      key: 'category',
      label: 'Category',
      value: search.category,
      options: CATEGORY_OPTIONS.map((k) => ({ value: k, label: categoryLabel(CATEGORY_KEYS[k]) })),
      onChange: (v) => onChange({ category: v as CategoryKey | undefined }),
    },
    {
      key: 'provider',
      label: 'Provider',
      value: search.provider,
      options: plainOptions(withCurrent(providers, search.provider)),
      onChange: (v) => onChange({ provider: v }),
    },
  ]
  if (environments.length > 0 || search.env)
    dimensions.push({
      key: 'env',
      label: 'Environment',
      value: search.env,
      options: plainOptions(withCurrent(environments, search.env)),
      onChange: (v) => onChange({ env: v }),
    })
  dimensions.push({
    key: 'assignee',
    label: 'Assignee',
    value: search.assignee,
    options: assigneeOptions,
    onChange: (v) => onChange({ assignee: v }),
  })
  if (labels.length > 0 || search.label)
    dimensions.push({
      key: 'label',
      label: 'Label',
      value: search.label,
      options: plainOptions(withCurrent(labels, search.label)),
      onChange: (v) => onChange({ label: v }),
    })
  return dimensions
}
