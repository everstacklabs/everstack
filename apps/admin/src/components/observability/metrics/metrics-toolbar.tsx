import { useMemo, useState } from 'react'
import dayjs from 'dayjs'
import { ui } from '@everstack/ui'
import { Download, RefreshCw, SlidersHorizontal, X } from 'lucide-react'
import { Badge } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { GRANULARITY_LABELS, type Granularity } from './buckets'
import { REQUEST_KINDS, REQUEST_KIND_LABELS, type RequestKind } from './catalog'
import { RANGE_PRESETS } from './time-window'

const {
  Button,
  DateTimePicker,
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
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

const CONTROL =
  'h-8 border-brand-main-600 bg-brand-main-800/50 text-sm text-white light:text-brand-main-50'
const SET_CHIP =
  'border-brand-secondary-500/40 bg-brand-secondary-600/20 text-brand-secondary-300'

/**
 * A filter dropdown. Once set it reads as a filled chip with its own clear
 * button, so a narrowed page is obvious at a glance. The filters have a row
 * of their own, so a set chip shows its whole value; only an unusually long
 * one (a long model id) truncates.
 */
export function FilterSelect({
  value,
  allLabel,
  options,
  optionLabel = (v) => v,
  onChange,
}: {
  value: string
  allLabel: string
  options: readonly string[]
  optionLabel?: (value: string) => string
  onChange: (value: string) => void
}) {
  const set = value !== 'all'
  return (
    <div className="flex shrink-0 items-center">
      <Select value={value} onValueChange={onChange}>
        <SelectTrigger
          className={cn(
            'h-8 w-auto min-w-0 max-w-56 text-sm [&>div]:min-w-0 [&>div]:gap-2 [&_[data-slot=select-value]]:min-w-0 [&_[data-slot=select-value]]:overflow-hidden',
            set ? cn(SET_CHIP, 'rounded-r-none border-r-0') : CONTROL,
          )}
        >
          <SelectValue placeholder={allLabel}>
            {set ? (
              <span className="block min-w-0 truncate">
                {optionLabel(value)}
              </span>
            ) : (
              allLabel
            )}
          </SelectValue>
        </SelectTrigger>
        <SelectContent className="border-brand-main-600 bg-brand-main-900">
          <SelectItem value="all">{allLabel}</SelectItem>
          {options.map((opt) => (
            <SelectItem key={opt} value={opt}>
              {optionLabel(opt)}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {set && (
        <button
          type="button"
          aria-label="Clear filter"
          onClick={() => onChange('all')}
          className={cn(
            SET_CHIP,
            'flex h-8 items-center rounded-r border border-l-0 pr-2 pl-1 transition-opacity hover:opacity-70',
          )}
        >
          <X className="size-3.5" />
        </button>
      )}
    </div>
  )
}

export function MetricsToolbar({
  part,
  provider,
  model,
  environment,
  kind,
  granularity,
  granularityOptions,
  compare,
  timeRange,
  from,
  to,
  providerOptions,
  modelOptions,
  environmentOptions,
  graphs,
  lastUpdatedAt,
  getExportPayload,
  onProviderChange,
  onModelChange,
  onEnvironmentChange,
  onKindChange,
  onGranularityChange,
  onCompareChange,
  onTimeRangeChange,
  onCustomRangeChange,
  onGraphToggle,
  onRefresh,
}: {
  provider: string
  model: string
  environment: string
  /** A request kind, or "all". */
  kind: string
  granularity: Granularity
  granularityOptions: Granularity[]
  compare: boolean
  timeRange: string
  from?: string
  to?: string
  providerOptions: string[]
  modelOptions: string[]
  environmentOptions: string[]
  /** The current tab's widgets, in order, with their visibility. */
  /**
   * The current tab's widgets, in order, with their visibility. Absent on a
   * custom dashboard, whose layout is the user's own.
   */
  graphs?: Array<{ id: string; label: string; visible: boolean }>
  lastUpdatedAt?: number
  getExportPayload: () => unknown
  onProviderChange: (value: string) => void
  onModelChange: (value: string) => void
  onEnvironmentChange: (value: string) => void
  onKindChange: (value: string) => void
  onGranularityChange: (value: string) => void
  onCompareChange: (value: boolean) => void
  onTimeRangeChange: (value: string) => void
  onCustomRangeChange: (range: { start: Date; end: Date }) => void
  onGraphToggle: (id: string, value: boolean) => void
  onRefresh: () => void
  /**
   * The page renders the toolbar twice: the time controls beside the tabs and
   * the filters on a row of their own, so set filters never get squeezed.
   */
  part: 'filters' | 'controls'
}) {
  const [rangeOpen, setRangeOpen] = useState(false)
  const customRange =
    from && to ? { start: new Date(from), end: new Date(to) } : null
  const formatCustomRange = () => {
    if (!customRange) return 'Select dates'
    return `${dayjs(customRange.start).format('MMM D, HH:mm')} - ${dayjs(customRange.end).format('MMM D, HH:mm')}`
  }
  const graphsCount = useMemo(
    () => (graphs ?? []).filter((g) => g.visible).length,
    [graphs],
  )
  const lastUpdated = lastUpdatedAt
    ? new Date(lastUpdatedAt).toLocaleTimeString()
    : 'never'

  const download = (format: 'json' | 'csv') => {
    const name = `metrics-board-${new Date().toISOString().replace(/[:.]/g, '-')}`
    let content = ''
    let mime = ''
    const exportPayload = getExportPayload()
    if (format === 'json') {
      // int64 proto fields are bigint, which JSON.stringify rejects.
      content = JSON.stringify(
        exportPayload,
        (_key, value: unknown) =>
          typeof value === 'bigint' ? value.toString() : value,
        2,
      )
      mime = 'application/json'
    } else {
      content = toCsv(exportPayload)
      mime = 'text/csv'
    }
    const blob = new Blob([content], { type: mime })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `${name}.${format}`
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    URL.revokeObjectURL(url)
  }

  return (
    <TooltipProvider>
      <div className="flex items-center justify-between gap-4">
        {part === 'filters' && (
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <FilterSelect
              value={environment}
              allLabel="All envs"
              options={environmentOptions}
              onChange={onEnvironmentChange}
            />
            <FilterSelect
              value={kind}
              allLabel="All kinds"
              options={REQUEST_KINDS}
              optionLabel={(k) => REQUEST_KIND_LABELS[k as RequestKind] ?? k}
              onChange={onKindChange}
            />
            <FilterSelect
              value={provider}
              allLabel="All providers"
              options={providerOptions}
              onChange={onProviderChange}
            />
            <FilterSelect
              value={model}
              allLabel="All models"
              options={modelOptions}
              onChange={onModelChange}
            />
          </div>
        )}

        {part === 'controls' && (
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
                    <SelectTrigger
                      className={cn(CONTROL, 'w-auto [&>div]:gap-2')}
                    >
                      <SelectValue>{formatCustomRange()}</SelectValue>
                    </SelectTrigger>
                  </PopoverTrigger>
                ) : (
                  <SelectTrigger
                    className={cn(CONTROL, 'w-auto [&>div]:gap-2')}
                  >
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
                      if (timeRange === 'custom')
                        setTimeout(() => setRangeOpen(true), 0)
                    }}
                  >
                    Custom
                  </SelectItem>
                </SelectContent>
              </Select>
              <PopoverContent
                className="w-auto rounded p-0"
                align="end"
                side="bottom"
              >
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

            <Select value={granularity} onValueChange={onGranularityChange}>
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
                  Overlay the previous period on charts and show each change in
                  tables. Headline numbers always compare.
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
                >
                  <Download className="size-3.5" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent
                align="end"
                className="border-brand-main-600 bg-brand-main-900"
              >
                <DropdownMenuItem onClick={() => download('csv')}>
                  Export CSV
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => download('json')}>
                  Export JSON
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>

            {graphs && (
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <Button
                  variant="outline"
                  className="font-normal h-8 gap-1.5 text-xs"
                >
                  <SlidersHorizontal className="size-3.5" />
                  Graphs{' '}
                  <Badge variant="secondary" className="text-xs">
                    {graphsCount}
                  </Badge>
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent
                align="end"
                className="border-brand-main-600 bg-brand-main-900"
              >
                <DropdownMenuLabel>Visible graphs</DropdownMenuLabel>
                <DropdownMenuSeparator />
                {graphs.map((graph) => (
                  <DropdownMenuCheckboxItem
                    key={graph.id}
                    checked={graph.visible}
                    onCheckedChange={(checked) =>
                      onGraphToggle(graph.id, Boolean(checked))
                    }
                  >
                    {graph.label}
                  </DropdownMenuCheckboxItem>
                ))}
              </DropdownMenuContent>
            </DropdownMenu>
            )}
          </div>
        )}
      </div>
    </TooltipProvider>
  )
}

function toCsv(payload: unknown): string {
  const rows: string[] = [['section', 'key', 'value'].join(',')]
  const flat = flatten(payload)
  for (const [key, value] of Object.entries(flat)) {
    rows.push(['metrics', csvEscape(key), csvEscape(String(value))].join(','))
  }
  return rows.join('\n')
}

function flatten(value: unknown, prefix = ''): Record<string, unknown> {
  if (value === null || value === undefined) return { [prefix]: '' }
  if (typeof value !== 'object') return { [prefix]: value }
  if (Array.isArray(value)) {
    return value.reduce<Record<string, unknown>>((acc, item, index) => {
      Object.assign(acc, flatten(item, `${prefix}[${index}]`))
      return acc
    }, {})
  }
  return Object.entries(value as Record<string, unknown>).reduce<
    Record<string, unknown>
  >((acc, [key, item]) => {
    Object.assign(acc, flatten(item, prefix ? `${prefix}.${key}` : key))
    return acc
  }, {})
}

function csvEscape(value: string): string {
  if (!/[",\n]/.test(value)) return value
  return `"${value.replace(/"/g, '""')}"`
}
