/**
 * The status sentence under a sandbox page, and the small marks it is built
 * from. One line, said once: what the thing is doing, then the facts that go
 * with it, separated by dots. An underlined phrase is a control.
 *
 * Same grammar as the logs summary (components/logs/logs-summary.tsx), so the
 * console reads like the rest of the product.
 */
import type { ReactNode } from 'react'
import { LoaderCircle } from 'lucide-react'
import { cn } from '@/lib/utils'
import { phaseLabel, phaseTone, type SandboxPhase, type SandboxTone } from './sandbox-model'

/** An underlined phrase that does something when pressed. */
export const PHRASE =
  'rounded-sm font-medium text-brand-main-200 underline decoration-dashed decoration-[var(--es-edge-strong)] decoration-1 underline-offset-4 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:opacity-50'

const TONE_TEXT: Record<SandboxTone, string> = {
  ok: 'text-success',
  warn: 'text-warning',
  bad: 'text-danger',
  idle: 'text-brand-main-300',
}

const TONE_PILL: Record<SandboxTone, string> = {
  ok: 'border-success-border bg-success-surface text-success',
  warn: 'border-warning-border bg-warning-surface text-warning',
  bad: 'border-danger-border bg-danger-surface text-danger',
  idle: 'border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] text-brand-main-300',
}

export function Spinner({ className }: { className?: string }) {
  return <LoaderCircle aria-hidden className={cn('size-3.5 shrink-0 animate-spin', className)} />
}

/** A dot or a spinner in the tone's colour, then a word. */
export function StateWord({
  tone,
  busy = false,
  children,
  className,
}: {
  tone: SandboxTone
  busy?: boolean
  children: ReactNode
  className?: string
}) {
  return (
    <span className={cn('inline-flex items-center gap-2 font-medium', TONE_TEXT[tone], className)}>
      {busy ? <Spinner className="size-3" /> : <span aria-hidden className="size-2 shrink-0 rounded-full bg-current" />}
      {children}
    </span>
  )
}

/** The state of a sandbox as a pill: the tab row and anywhere space is tight. */
export function StatePill({ phase, className, labelClassName }: { phase: SandboxPhase; className?: string; labelClassName?: string }) {
  const tone = phaseTone(phase)
  return (
    <span
      className={cn(
        'inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border px-2 text-xs font-medium',
        TONE_PILL[tone],
        className,
      )}
    >
      {tone === 'warn' ? (
        <Spinner className="size-3" />
      ) : (
        <span aria-hidden className="size-1.5 shrink-0 rounded-full bg-current" />
      )}
      <span className={labelClassName}>{phaseLabel(phase)}</span>
    </span>
  )
}

export function StatusLine({
  label,
  children,
  className,
}: {
  /** What the line describes, for assistive tech. */
  label: string
  children: ReactNode
  className?: string
}) {
  return (
    <footer
      aria-label={label}
      className={cn(
        'flex min-h-9 max-h-[25dvh] shrink-0 flex-wrap items-center gap-x-2.5 gap-y-1 overflow-y-auto wrap-anywhere border-t border-[var(--es-edge)] px-4 py-1.5 text-sm tabular-nums text-brand-main-400 max-sm:text-xs',
        className,
      )}
    >
      {children}
    </footer>
  )
}

/** The dot between two facts. */
export function Sep() {
  return <span aria-hidden className="size-1 shrink-0 rounded-full bg-brand-main-450" />
}

/** The facts pushed to the line's right end. */
export function StatusRight({ children }: { children: ReactNode }) {
  return <span className="ml-auto flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 sm:pl-6 empty:hidden">{children}</span>
}

/** A number or name inside the sentence. */
export function Strong({ children, className }: { children: ReactNode; className?: string }) {
  return <b className={cn('font-medium text-brand-main-200', className)}>{children}</b>
}
