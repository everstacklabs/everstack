import { useEffect, useRef, useState } from 'react'
import dayjs from 'dayjs'
import { ui } from '@everstack/ui'
import { RefreshCw, Search, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { RANGE_PRESETS } from '@/components/observability/metrics/time-window'
import {
  STATUS_TABS,
  STATUS_TAB_LABELS,
  formatTotal,
  statusTabCount,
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
