import { useState } from 'react'
import dayjs from 'dayjs'
import { Download, RefreshCw, X } from 'lucide-react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { GRANULARITY_LABELS } from '../metrics/buckets'
import { RANGE_PRESETS } from '../metrics/time-window'
import type { OutcomeGranularity } from './window'

const {
  Button,
  DateTimePicker,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
  Tooltip,
  TooltipProvider,
} = ui

// Same control styles as the Metrics toolbar.
const CONTROL =
  'h-8 border-brand-main-600 bg-brand-main-800/50 text-sm text-white light:text-brand-main-50'
const SET_CHIP =
  'border-brand-secondary-500/40 bg-brand-secondary-600/20 text-brand-secondary-300'

/** The agent filter: a chip with its own clear button once set. */
export function AgentFilter({
  value,
  options,
  onChange,
}: {
  value: string
  options: Array<{ id: string; label: string }>
  onChange: (value: string) => void
}) {
  const set = value !== 'all'
  const label = options.find((o) => o.id === value)?.label ?? value
}

/** Time range, buckets, compare, refresh and export, as on the Metrics page. */
export function OutcomesControls({
  timeRange,
  from,
  to,
  granularity,
  granularityOptions,
  compare,
  lastUpdatedAt,
  canExport,
  onTimeRangeChange,
  onCustomRangeChange,
  onGranularityChange,
  onCompareChange,
  onRefresh,
  onExport,
}: {
  timeRange: string
  from?: string
  to?: string
  granularity: OutcomeGranularity
  granularityOptions: OutcomeGranularity[]
  compare: boolean
  lastUpdatedAt?: number
  canExport: boolean
  onTimeRangeChange: (value: string) => void
  onCustomRangeChange: (range: { start: Date; end: Date }) => void
  onGranularityChange: (value: OutcomeGranularity) => void
  onCompareChange: (value: boolean) => void
  onRefresh: () => void
  onExport: (format: 'csv' | 'json') => void
}) {
  const [rangeOpen, setRangeOpen] = useState(false)
  const customRange = from && to ? { start: new Date(from), end: new Date(to) } : null
  const customLabel = customRange
    ? `${dayjs(customRange.start).format('MMM D, HH:mm')} - ${dayjs(customRange.end).format('MMM D, HH:mm')}`
    : 'Select dates'
  const lastUpdated = lastUpdatedAt ? new Date(lastUpdatedAt).toLocaleTimeString() : 'never'

  return (
    <TooltipProvider>
      <div className="flex shrink-0 items-center gap-2">
        <Popover open={rangeOpen} onOpenChange={setRangeOpen}>
          <Select
            value={timeRange}
            onValueChange={(value) => {
              if (value === 'custom') setRangeOpen(true)
              onTimeRangeChange(value)
            }}
          >
            {timeRange === 'custom' ? (
              <PopoverTrigger asChild>
                <SelectTrigger className={cn(CONTROL, 'w-auto [&>div]:gap-2')}>
                  <SelectValue>{customLabel}</SelectValue>
                </SelectTrigger>
              </PopoverTrigger>
            ) : (
              <SelectTrigger className={cn(CONTROL, 'w-auto [&>div]:gap-2')}>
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
                  if (timeRange === 'custom') setTimeout(() => setRangeOpen(true), 0)
                }}
              >
                Custom
              </SelectItem>
            </SelectContent>
          </Select>
          <PopoverContent className="w-auto rounded p-0" align="end" side="bottom">
            <DateTimePicker
              dateRange={customRange}
              onDateRangeChange={(range: { start: Date; end: Date }) => {
                onCustomRangeChange(range)
                setRangeOpen(false)
              }}
              onOpenChange={setRangeOpen}
            />
          </PopoverContent>
        </Popover>

        <Select value={granularity} onValueChange={(v) => onGranularityChange(v as OutcomeGranularity)}>
          <SelectTrigger className={cn(CONTROL, 'w-auto [&>div]:gap-2')}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className="border-brand-main-600 bg-brand-main-900">
            {granularityOptions.map((g) => (
              <SelectItem key={g} value={g}>
                {GRANULARITY_LABELS[g]}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <Tooltip
          content={
            <span className="block w-max max-w-[240px] px-2 py-1 text-xs text-white light:text-brand-main-50">
              Overlay the previous period on charts. Values always compare.
            </span>
          }
        >
          <label className="flex h-8 cursor-pointer items-center gap-2 rounded border border-brand-main-600 bg-brand-main-800/50 px-2 text-xs whitespace-nowrap text-white/70 light:text-black/70">
            Compare
            <Switch checked={compare} onCheckedChange={onCompareChange} />
          </label>
        </Tooltip>

        <Button
          variant="outline"
          className="h-8 w-8"
          onClick={onRefresh}
          title={`Last updated ${lastUpdated}`}
          aria-label="Refresh"
        >
          <RefreshCw className="size-3.5" />
        </Button>

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              variant="outline"
              size="icon"
              className="h-8 w-8"
              aria-label="Export"
              disabled={!canExport}
            >
              <Download className="size-3.5" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="border-brand-main-600 bg-brand-main-900">
            <DropdownMenuItem onClick={() => onExport('csv')}>Export scores as CSV</DropdownMenuItem>
            <DropdownMenuItem onClick={() => onExport('json')}>Export JSON</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </TooltipProvider>
  )
}

/** Saves text as a file in the browser. */
export function downloadText(name: string, content: string, mime: string) {
  const blob = new Blob([content], { type: mime })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}
