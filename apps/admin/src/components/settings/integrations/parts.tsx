import { PageSummary } from '@/components/layout/shell/page-summary'
// The Integrations page's pieces: a section that opens with one sentence,
// rows with a lead, a count, the things it reaches and a meta on the right,
// findings under a row with their fix, and the chips that name a
// destination or a GitHub account.
import { forwardRef, type ComponentPropsWithoutRef, type ReactNode } from 'react'
import { Iconify } from '@everstack/ui/icons'
import { SkelLine } from '@everstack/ui/rows'
import { cn } from '@/lib/utils'
import { SEVERITY } from './alert-routing'

export const CHIP =
  'inline-flex h-7 max-w-full min-w-0 items-center gap-1.5 rounded-md bg-[var(--es-control-bg)] px-2 text-[13px] text-brand-main-100 shadow-[inset_0_0_0_0.5px_var(--es-edge)]'
const CHIP_BUTTON =
  'outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-press)] data-[state=open]:text-brand-main-50'

/** A section of the page: a small label, the sentence that sums it up, and its actions. */
export function Section({ label, headline, actions, children, id }: {
  id: string
  label: string
  headline?: ReactNode
  actions?: ReactNode
  children?: ReactNode
}) {
  return (
    <section aria-labelledby={`${id}-label`} className="es-rule-b">
      <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-3 px-4 pt-4 pb-3">
        <div className="min-w-0 flex-1 basis-80">
          <p id={`${id}-label`} className="mb-2 text-[13px] font-medium text-brand-main-200">{label}</p>
          {headline && <PageSummary className="p-0">{headline}</PageSummary>}
        </div>
        {actions && <div className="flex max-w-full flex-wrap items-center gap-2 max-md:[&>*:last-child]:min-w-0">{actions}</div>}
      </div>
      {children}
    </section>
  )
}

/**
 * One row: the lead (what it is), a count, what it reaches, and a meta on
 * the right. Findings sit under it, lined up with what it reaches. On a
 * phone the parts stack.
 */
export function Row({ lead, count, children, meta, findings }: {
  lead: ReactNode
  count?: ReactNode
  children?: ReactNode
  meta?: ReactNode
  findings?: ReactNode
}) {
  return (
    <div className="border-t border-[var(--es-edge)] px-4 py-2.5">
      <div className="grid grid-cols-[1fr_auto] items-center gap-x-4 gap-y-1.5 md:grid-cols-[minmax(0,252px)_88px_minmax(0,1fr)_auto]">
        <div className="min-w-0 text-[13px] font-medium text-brand-main-50">{lead}</div>
        <div className="text-[13px] text-brand-main-400 max-md:text-right">{count}</div>
        <div className={cn("col-span-2 flex min-w-0 flex-wrap items-center gap-1.5", meta ? "md:col-span-1" : "md:col-span-2")}>{children}</div>
        {meta && <div className="col-span-2 text-xs text-brand-main-400 md:col-span-1 md:text-right">{meta}</div>}
      </div>
      {findings && <div className="mt-2 space-y-2 md:ml-[calc(252px+88px+2rem)]">{findings}</div>}
    </div>
  )
}

/** Something under a row that needs the user, with its fix. */
export function Finding({ children, note, actions, tone = 'warn' }: {
  children: ReactNode
  note?: ReactNode
  actions?: ReactNode
  tone?: 'warn' | 'ok' | 'muted'
}) {
  const icon = tone === 'warn' ? 'lucide:triangle-alert' : tone === 'ok' ? 'lucide:check' : 'lucide:info'
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <Iconify.Icon
        icon={icon}
        aria-hidden
        className={cn('size-4 shrink-0 self-start mt-0.5', tone === 'warn' ? 'text-warning' : tone === 'ok' ? 'text-success' : 'text-brand-main-400')}
      />
      <div className="min-w-0 flex-1 basis-60 text-[13px] text-brand-main-200">
        <p>{children}</p>
        {note && <p className="mt-0.5 text-xs text-brand-main-400">{note}</p>}
      </div>
      {actions && <div className="flex shrink-0 flex-wrap items-center gap-2 max-md:ml-7">{actions}</div>}
    </div>
  )
}

/** A named thing (destination, account) as a chip; a button when it opens. */
export const Chip = forwardRef<HTMLButtonElement, ComponentPropsWithoutRef<'button'> & { icon?: string; meta?: ReactNode; static?: boolean }>(
  function Chip({ icon, meta, children, className, static: isStatic, ...rest }, ref) {
    const body = (
      <>
        {icon && <Iconify.Icon icon={icon} aria-hidden className="size-3.5 shrink-0 text-brand-main-300" />}
        <span data-ph-mask="" className="truncate">{children}</span>
        {meta && <span className="shrink-0 text-xs text-brand-main-400">{meta}</span>}
      </>
    )
    if (isStatic) return <span className={cn(CHIP, className)}>{body}</span>
    return (
      <button ref={ref} type="button" className={cn(CHIP, CHIP_BUTTON, className)} {...rest}>
        {body}
      </button>
    )
  },
)

export function ChipSkeletons({ widths }: { widths: string[] }) {
  return (
    <>
      {widths.map((w, i) => (
        <span key={i} className={cn('h-7 rounded-md bg-[var(--es-skel)]', w)} />
      ))}
    </>
  )
}

export function MetaSkeleton() {
  return <SkelLine className="ml-auto h-2 w-24 max-md:ml-0" />
}

const SEVERITY_META: Record<number, { label: string; icon: string }> = {
  [SEVERITY.CRITICAL]: { label: 'Critical', icon: 'lucide:signal-high' },
  [SEVERITY.WARNING]: { label: 'Warning', icon: 'lucide:signal-medium' },
  [SEVERITY.INFO]: { label: 'Info', icon: 'lucide:signal-low' },
}

export function severityLabel(severity: number) {
  return SEVERITY_META[severity]?.label ?? 'Unknown'
}

export function SeverityLead({ severity }: { severity: number }) {
  const meta = SEVERITY_META[severity]
  return (
    <span className="inline-flex items-center gap-2">
      <Iconify.Icon icon={meta?.icon ?? 'lucide:signal'} aria-hidden className="size-4 text-brand-main-300" />
      {meta?.label}
    </span>
  )
}

/** What a destination takes, as a phrase. */
export const MIN_SEVERITY_OPTIONS = [
  { value: SEVERITY.CRITICAL, label: 'Critical only', short: 'Critical only', phrase: 'critical only' },
  { value: SEVERITY.WARNING, label: 'Warning and above', short: 'Warning and up', phrase: 'warning and above' },
  { value: SEVERITY.INFO, label: 'Everything', short: 'Everything', phrase: 'everything' },
] as const

export function takesPhrase(minSeverity: number) {
  return MIN_SEVERITY_OPTIONS.find((o) => o.value === minSeverity)?.phrase ?? 'everything'
}

export function plural(count: number, one: string, many = `${one}s`) {
  return `${count} ${count === 1 ? one : many}`
}

/** "a", "a and b", "a, b and c", "a, b and 3 more". */
export function joinNames(names: ReactNode[], max = 3): ReactNode {
  if (names.length === 0) return null
  const shown = names.slice(0, names.length > max ? max - 1 : max)
  const rest = names.length - shown.length
  const parts: ReactNode[] = []
  shown.forEach((n, i) => {
    if (i > 0) parts.push(i === shown.length - 1 && rest === 0 ? ' and ' : ', ')
    parts.push(<span key={i}>{n}</span>)
  })
  if (rest > 0) parts.push(` and ${rest} more`)
  return parts
}

/** "just now", "5 minutes ago", "2 hours ago", "6 days ago", "3 Dec". */
export function ago(date: Date, now = new Date()): string {
  const s = Math.max(0, Math.round((now.getTime() - date.getTime()) / 1000))
  if (s < 60) return 'just now'
  const m = Math.round(s / 60)
  if (m < 60) return `${plural(m, 'minute')} ago`
  const h = Math.round(m / 60)
  if (h < 24) return `${plural(h, 'hour')} ago`
  const d = Math.round(h / 24)
  if (d < 30) return `${plural(d, 'day')} ago`
  return date.toLocaleDateString(undefined, { day: 'numeric', month: 'short', ...(date.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }) })
}

export function shortDate(value: Date | string | undefined): string | undefined {
  if (!value) return undefined
  const d = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(d.getTime())) return undefined
  const now = new Date()
  return d.toLocaleDateString(undefined, { day: 'numeric', month: 'short', ...(d.getFullYear() === now.getFullYear() ? {} : { year: 'numeric' }) })
}
