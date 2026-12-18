import type { ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { InfoTip } from '@everstack/ui/rows'
import { cn } from '@/lib/utils'

const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

// The Settings page's pieces: a titled card per area, opening with one
// headline (the state in a few words) and a supporting line, then a few
// rows of label and control. Explanations live behind the info icon so
// the page reads as values, not paragraphs.
//
// Type and colour, three steps each:
//   15px medium, brand-main-50: the sandbox name and each card's headline
//   13px, brand-main-100: row labels and values; section titles in 200
//   12px, brand-main-400: supporting lines, links, buttons, code

export const SETTINGS_LINK = 'text-xs text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50 disabled:opacity-50 disabled:no-underline'
export const CARD = 'es-card min-w-0 rounded-[10px] wrap-anywhere'

/** A time people read at a glance: "today at 10:31", "yesterday at 02:00", "5 Dec, 02:00". */
export function friendlyTime(value: string | number | Date | undefined, now = new Date()): string {
  if (value === undefined || value === '') return 'unknown'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return 'unknown'
  const clock = date.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
  const dayStart = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  const days = Math.round((dayStart(date) - dayStart(now)) / 86_400_000)
  if (days === 0) return `today at ${clock}`
  if (days === -1) return `yesterday at ${clock}`
  if (days === 1) return `tomorrow at ${clock}`
  const sameYear = date.getFullYear() === now.getFullYear()
  const day = date.toLocaleDateString(undefined, { day: 'numeric', month: 'short', ...(sameYear ? {} : { year: 'numeric' }) })
  return `${day}, ${clock}`
}

/** One area of settings: a title above, then a card. */
export function SettingsCard({ id, title, info, action, headline, sub, children }: {
  id: string
  title: string
  info?: string
  action?: ReactNode
  headline?: ReactNode
  sub?: ReactNode
  children?: ReactNode
}) {
  return (
    <section id={id} aria-labelledby={`${id}-title`} className="min-w-0 scroll-mt-4">
      <div className="mb-2.5 flex min-h-8 flex-wrap items-center justify-between gap-x-3 gap-y-2">
        <div className="flex min-w-0 items-center gap-1.5 wrap-anywhere">
          <h2 id={`${id}-title`} className="text-[13px] font-medium text-brand-main-200">{title}</h2>
          {info && <InfoTip label={`About ${title.toLowerCase()}`}>{info}</InfoTip>}
        </div>
        {action && <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2">{action}</div>}
      </div>
      <div className={CARD}>
        {(headline || sub) && (
          <div className="px-4 pt-4 pb-1">
            {headline && <p className="text-[15px] font-medium text-brand-main-50">{headline}</p>}
            {sub && <p className="mt-0.5 text-xs text-brand-main-400">{sub}</p>}
          </div>
        )}
        {children && <div className="px-4 [&>*:first-child]:border-t-0">{children}</div>}
        {!children && (headline || sub) && <div className="h-3" />}
      </div>
    </section>
  )
}

/**
 * A row in a card or a dialog: a label with an optional detail line under
 * it, and the control or action on the right.
 */
export function SettingsRow({ label, detail, children, labelFor }: {
  label: ReactNode
  detail?: ReactNode
  /** The control or actions, on the right. */
  children?: ReactNode
  /** The id of the control the label names. */
  labelFor?: string
}) {
  return (
    <div className="flex min-h-12 flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-[var(--es-edge)] py-2.5">
      <div className="min-w-0 flex-[1_1_8rem] wrap-anywhere">
        {labelFor
          ? <label htmlFor={labelFor} className="block text-[13px] text-brand-main-100">{label}</label>
          : <div className="text-[13px] text-brand-main-100">{label}</div>}
        {detail && <div className="mt-0.5 break-words text-xs text-brand-main-400">{detail}</div>}
      </div>
      {children && <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 [&>*]:max-w-full">{children}</div>}
    </div>
  )
}

/** A quiet sentence in place of rows. */
export function SettingsNote({ children, tone }: { children: ReactNode; tone?: 'bad' }) {
  return (
    <p className={cn('border-t border-[var(--es-edge)] py-3 text-xs', tone === 'bad' ? 'text-danger' : 'text-brand-main-400')}>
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
      <SelectTrigger aria-label={label} title={title} className="h-8 w-48 max-w-full text-xs">
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {options.map((option) => (
          <SelectItem key={option.value} value={option.value} className="text-xs">{option.label}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
