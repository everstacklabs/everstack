/**
 * The one status mark for deployments: a release's state in a list row, the
 * state at the top of its page, a build step, a replica's health. Every
 * state has one colour, wherever it is drawn:
 *
 *   green    ready, live, succeeded, healthy
 *   red      failed, error, unhealthy
 *   grey     cancelled, skipped, stale, retired
 *   neutral  queued, building, in progress (with a spinner)
 *
 * Work in progress is never amber: it is not a warning.
 */
import type { ReactNode } from 'react'
import { LoaderCircle } from 'lucide-react'
import { cn } from '@/lib/utils'

export type StatusTone = 'good' | 'bad' | 'quiet' | 'busy'

export type StatusName =
  | 'ready'
  | 'live'
  | 'succeeded'
  | 'healthy'
  | 'failed'
  | 'error'
  | 'unhealthy'
  | 'cancelled'
  | 'skipped'
  | 'stale'
  | 'retired'
  | 'pending'
  | 'queued'
  | 'building'
  | 'starting'
  | 'in_progress'

const STATUS: Record<StatusName, { tone: StatusTone; label: string }> = {
  ready: { tone: 'good', label: 'Ready' },
  live: { tone: 'good', label: 'Live' },
  succeeded: { tone: 'good', label: 'Succeeded' },
  healthy: { tone: 'good', label: 'Healthy' },
  failed: { tone: 'bad', label: 'Failed' },
  error: { tone: 'bad', label: 'Error' },
  unhealthy: { tone: 'bad', label: 'Unhealthy' },
  cancelled: { tone: 'quiet', label: 'Cancelled' },
  skipped: { tone: 'quiet', label: 'Skipped' },
  stale: { tone: 'quiet', label: 'Stale' },
  retired: { tone: 'quiet', label: 'Retired' },
  // Not started yet: nothing is happening, so it does not spin.
  pending: { tone: 'quiet', label: 'Pending' },
  queued: { tone: 'busy', label: 'Queued' },
  building: { tone: 'busy', label: 'Building' },
  starting: { tone: 'busy', label: 'Starting' },
  in_progress: { tone: 'busy', label: 'In progress' },
}

export const statusTone = (name: StatusName): StatusTone => STATUS[name].tone
export const statusLabel = (name: StatusName): string => STATUS[name].label

const TONE_TEXT: Record<StatusTone, string> = {
  good: 'text-success',
  bad: 'text-danger',
  quiet: 'text-brand-main-400',
  busy: 'text-brand-main-200',
}

const TONE_PILL: Record<StatusTone, string> = {
  good: 'border-success-border bg-success-surface text-success',
  bad: 'border-danger-border bg-danger-surface text-danger',
  quiet: 'border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] text-brand-main-400',
  busy: 'border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] text-brand-main-200',
}

/** The tone's mark: a dot, or a spinner while something is happening. */
function Mark({ tone, small }: { tone: StatusTone; small?: boolean }) {
  if (tone === 'busy') return <LoaderCircle aria-hidden className={cn('shrink-0 animate-spin motion-reduce:animate-none', small ? 'size-3' : 'size-3.5')} />
  return <span aria-hidden className={cn('shrink-0 rounded-full bg-current', small ? 'size-1.5' : 'size-2')} />
}

/**
 * A status as a dot and a word (list rows, sentences), or as a pill (the
 * top of a page). `children` replaces the word when a place has a better
 * one for the same state ("Checking readiness" while building).
 */
export function Status({
  name,
  pill = false,
  children,
  className,
}: {
  name: StatusName
  pill?: boolean
  children?: ReactNode
  className?: string
}) {
  const { tone, label } = STATUS[name]
  if (pill) {
    return (
      <span data-status={name} className={cn('inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border px-2 text-xs font-medium', TONE_PILL[tone], className)}>
        <Mark tone={tone} small />
        {children ?? label}
      </span>
    )
  }
  return (
    <span data-status={name} className={cn('inline-flex min-w-0 items-center gap-2 text-sm font-medium', TONE_TEXT[tone], className)}>
      <Mark tone={tone} />
      <span className="min-w-0 truncate">{children ?? label}</span>
    </span>
  )
}

/** An informational mark beside a status ("Current"): neutral, never coloured. */
export const INFO_BADGE =
  'inline-flex h-[18px] shrink-0 items-center gap-1 rounded-full bg-[var(--es-hover)] px-1.5 text-[11px] font-medium text-brand-main-300'
