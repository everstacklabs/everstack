/**
 * A page's time scope as one pill in the product tab row ("Last 24 hours ·
 * Hourly"), as on Logs, Traces and Issues. Its popover holds the presets and
 * a custom range, and, below them, whatever else scopes time on that page
 * (Metrics: the bucket size and Compare).
 *
 * The pill is page-agnostic: the page passes its presets and the words for
 * the pill. Wrap it in PageTabsTrailing.
 */
import { useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { ChevronDown } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'

const { DateTimePicker, Popover, PopoverContent, PopoverTrigger, Switch } = ui

export type TimeScopePreset = {
  key: string
  label: string
  /** Shown but not pickable; `note` says why ("Beyond 1 day"). */
  disabled?: boolean
  note?: string
}

export function TimeScopePill({
  label,
  presets,
  active,
  custom,
  onPreset,
  onCustom,
  minDate,
  children,
}: {
  /** What the pill says: the window, and the bucket size when there is one. */
  label: string
  presets: readonly TimeScopePreset[]
  /** The active preset's key; anything else means a custom range. */
  active: string
  custom: { start: Date; end: Date } | null
  onPreset: (key: string) => void
  onCustom: (range: { start: Date; end: Date }) => void
  /** The earliest instant a custom range may start at. */
  minDate?: Date
  /** More scope under the calendar: TimeScopeOptions, TimeScopeToggle. */
  children?: ReactNode
}) {
  const [open, setOpen] = useState(false)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label="Time range"
          className="inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md bg-[var(--es-control-bg)] pr-2 pl-2.5 text-sm tabular-nums text-brand-main-50 shadow-[0_0_0_0.5px_var(--es-edge-strong)] outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-press)]"
        >
          <span data-tab-label className="whitespace-nowrap">{label}</span>
          <ChevronDown className="size-3.5 text-brand-main-400" aria-hidden />
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" sideOffset={6} className="w-auto max-w-[calc(100vw-2rem)] p-0">
        <DateTimePicker
          dateRange={custom}
          onDateRangeChange={(r: { start: Date; end: Date }) => {
            onCustom(r)
            setOpen(false)
          }}
          onOpenChange={setOpen}
          minDate={minDate}
          presets={presets.map((p) => ({
            label: p.label,
            active: p.key === active,
            disabled: p.disabled,
            note: p.note,
            onSelect: () => {
              onPreset(p.key)
              setOpen(false)
            },
          }))}
        />
        {children && <div className="space-y-2.5 px-3.5 py-3 shadow-[inset_0_0.5px_0_0_var(--es-edge)]">{children}</div>}
      </PopoverContent>
    </Popover>
  )
}

/** A labelled row of choices under the calendar: the bucket size. */
export function TimeScopeOptions<T extends string>({
  label,
  value,
  options,
  onChange,
}: {
  label: string
  value: T
  options: ReadonlyArray<{ value: T; label: string }>
  onChange: (value: T) => void
}) {
  return (
    <div className="flex items-center gap-3">
      <span className="w-24 shrink-0 text-xs text-brand-main-400">{label}</span>
      <div role="radiogroup" aria-label={label} className="flex flex-wrap items-center gap-0.5">
        {options.map((o) => (
          <button
            key={o.value}
            type="button"
            role="radio"
            aria-checked={o.value === value}
            onClick={() => onChange(o.value)}
            className={cn(
              'h-6 rounded-md px-2 text-xs whitespace-nowrap text-brand-main-400 outline-none transition-colors hover:text-brand-main-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
              'aria-checked:bg-[var(--es-hover)] aria-checked:text-brand-main-50',
            )}
          >
            {o.label}
          </button>
        ))}
      </div>
    </div>
  )
}

/** A labelled switch under the calendar: Compare. */
export function TimeScopeToggle({
  label,
  hint,
  checked,
  onChange,
}: {
  label: string
  hint?: string
  checked: boolean
  onChange: (checked: boolean) => void
}) {
  return (
    <label className="flex cursor-pointer items-start gap-3">
      <span className="min-w-0 flex-1">
        <span className="block text-xs text-brand-main-100">{label}</span>
        {hint && <span className="mt-0.5 block max-w-72 text-[11.5px] leading-snug text-brand-main-400">{hint}</span>}
      </span>
      <Switch checked={checked} onCheckedChange={onChange} />
    </label>
  )
}
