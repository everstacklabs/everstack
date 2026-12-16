/**
 * The parts a deployments form page is made of: the page's frame, a titled
 * card, a labelled field, a checkbox line, and the row that keeps the
 * page's one action in reach.
 */
import { useId, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@/lib/utils'
import { CARD } from '../settings-rows'

const { Checkbox } = ui

export const FIELD = 'h-8 text-[13px]'
export const META = 'text-brand-main-400'

export function Section({ title, children }: { title: string; children: ReactNode }) {
  const headingId = useId()
  return (
    <section aria-labelledby={headingId} className="min-w-0">
      <h2 id={headingId} className="mb-2.5 text-[13px] font-medium text-brand-main-200">{title}</h2>
      <div className={cn(CARD, 'space-y-4 p-4')}>{children}</div>
    </section>
  )
}

export function Field({ label, hint, children, className }: { label: string; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <label className={cn('flex min-w-0 flex-col gap-1', className)}>
      <span className={cn('text-xs', META)}>{label}</span>
      {children}
      {hint && <span className={cn('text-xs', META)}>{hint}</span>}
    </label>
  )
}

export function Check({ checked, onChange, disabled, label, children }: { checked: boolean; onChange: (next: boolean) => void; disabled?: boolean; label: string; children: ReactNode }) {
  return (
    <label className="flex items-start gap-2.5 text-[13px] text-brand-main-100">
      <Checkbox checked={checked} disabled={disabled} onCheckedChange={(value) => onChange(value === true)} aria-label={label} className="mt-0.5" />
      <span className="min-w-0">{children}</span>
    </label>
  )
}

/** The page's frame: a title, a line about it, the form, and Deploy kept in reach. */
export function Frame({ title, sub, children, inline }: { title: string; sub: ReactNode; children: ReactNode; inline?: boolean }) {
  if (inline) return <>{sub && <p className={cn('mb-2 text-[13px]', META)}>{sub}</p>}{children}</>
  return (
    <div className="min-h-0 flex-1 overflow-auto">
      <div className="flex min-h-full max-w-[46rem] flex-col px-4 pt-6 md:px-6">
        <h1 className="font-head text-[22px] font-semibold leading-7 tracking-tight text-brand-main-50">{title}</h1>
        <p className={cn('mt-1.5 text-sm leading-[21px]', META)}>{sub}</p>
        {children}
      </div>
    </div>
  )
}

/** The page's action row: the submit button, Cancel, and a sentence on what is missing or what will happen. */
export function FormFooter({
  label,
  busyLabel,
  icon = 'lucide:rocket',
  busy,
  disabled,
  note,
  error,
  onCancel,
  children,
}: {
  label: string
  /** The button's words while the request is out. */
  busyLabel?: string
  icon?: string
  busy: boolean
  disabled: boolean
  note: ReactNode
  error?: Error | null
  onCancel: () => void
  /** A second action, after Cancel. */
  children?: ReactNode
}) {
  return (
    <>
      {error && (
        <p role="alert" className="mt-5 rounded-md border border-danger-border bg-danger-surface px-3.5 py-3 text-[13px] text-danger">
          {error.message}
        </p>
      )}
      {/* The action stays in reach however tall the form or short the window. */}
      <div className="sticky bottom-0 mt-auto flex flex-wrap items-center gap-x-3.5 gap-y-2 bg-[var(--es-raised-bg)] pb-6 pt-6">
        <Button type="submit" disabled={disabled || busy}>
          {busy ? <Iconify.Icon aria-hidden icon="lucide:loader-circle" className="size-3.5 animate-spin" /> : <Iconify.Icon aria-hidden icon={icon} className="size-3.5" />}
          {busy ? (busyLabel ?? label) : label}
        </Button>
        <Button type="button" variant="transparent" className="text-brand-main-300" disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
        {children}
        <p className={cn('min-w-0 text-[13px]', META)}>{note}</p>
      </div>
    </>
  )
}
