import type { ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { cn } from '@/lib/utils'

const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

// The Settings page is one list of rows: a label, the value or control, a
// sentence about it, and an action at the far end. Groups open with a title
// row in the same grid, so every column lines up down the page.

const GRID = 'grid gap-x-6 gap-y-1 px-4 md:grid-cols-[180px_minmax(0,340px)_minmax(0,1fr)_auto] md:items-center'

export const SETTINGS_LINK = 'text-[13px] text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50 disabled:opacity-50 disabled:no-underline'

export function SettingsGroup({ id, title, hint, action, children }: {
  id: string
  title: string
  hint?: ReactNode
  action?: ReactNode
  children: ReactNode
}) {
  return (
    <section id={id} aria-labelledby={`${id}-title`} className="scroll-mt-2 pt-5">
      <div className={cn(GRID, 'min-h-11 border-b border-[var(--es-edge)] py-2')}>
        <h2 id={`${id}-title`} className="text-[13px] font-medium text-brand-main-50">{title}</h2>
        <p className="text-[13px] text-brand-main-400 md:col-span-2">{hint}</p>
        <div className="flex justify-start md:justify-end">{action}</div>
      </div>
      {children}
    </section>
  )
}

/**
 * One row. `wide` lets the value run across the value and note columns, for
 * rows that are a sentence rather than a setting.
 */
export function SettingsRow({ label, children, note, action, wide, labelId }: {
  label?: ReactNode
  children?: ReactNode
  note?: ReactNode
  action?: ReactNode
  wide?: boolean
  labelId?: string
}) {
  return (
    <div className={cn(GRID, 'min-h-11 border-b border-[var(--es-edge)] py-2')}>
      <div id={labelId} className="text-[13px] text-brand-main-300">{label}</div>
      <div className={cn('min-w-0 text-[13px] text-brand-main-50', wide && 'md:col-span-2')}>{children}</div>
      {!wide && <div className="min-w-0 text-[13px] text-brand-main-400">{note}</div>}
      <div className="flex items-center gap-2 md:justify-end">{action}</div>
    </div>
  )
}

/** A quiet sentence in place of a group's rows. */
export function SettingsNote({ children, tone }: { children: ReactNode; tone?: 'bad' }) {
  return (
    <p className={cn('border-b border-[var(--es-edge)] px-4 py-3 text-[13px]', tone === 'bad' ? 'text-danger' : 'text-brand-main-400')}>
      {children}
    </p>
  )
}

export function SettingsSelect<T extends string>({ value, options, onChange, disabled, label, title, placeholder = 'Default' }: {
  value: T | undefined
  options: { value: T; label: string }[]
  onChange: (value: T) => void
  disabled?: boolean
  label: string
  title?: string
  placeholder?: string
}) {
  return (
    <Select value={value} onValueChange={(next) => onChange(next as T)} disabled={disabled}>
      <SelectTrigger aria-label={label} title={title} className="h-8 w-full text-[13px]">
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {options.map((option) => (
          <SelectItem key={option.value} value={option.value}>{option.label}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
