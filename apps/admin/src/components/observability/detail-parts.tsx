/**
 * The pieces of the observability detail pages (a session, a user, a trace
 * comparison): a strip of figures in one card, and titled sections below it.
 * Labels render while the data loads; only the figures are placeholders.
 */
import { useId, type ReactNode } from 'react'
import { SkelLine } from '@everstack/ui/rows'
import { CARD } from '@/components/deployments/sandbox/settings-rows'
import { cn } from '@/lib/utils'

export type Figure = {
  label: string
  value: ReactNode
  /** Only a figure the reader must act on is coloured (errors, a slower run). */
  tone?: 'danger' | 'warning' | 'success'
}

const TONE = { danger: 'text-danger', warning: 'text-warning', success: 'text-success' } as const

/** The page's headline figures, side by side in one card. */
export function FigureStrip({
  label,
  figures,
  loading,
  className = 'grid-cols-2 md:grid-cols-5',
}: {
  label: string
  figures: Figure[]
  loading?: boolean
  /** The grid's columns; five across by default. */
  className?: string
}) {
  const headingId = useId()
  return (
    <section
      aria-labelledby={headingId}
      aria-busy={loading || undefined}
      className={cn(CARD, 'grid gap-px overflow-hidden', className)}
    >
      <h2 id={headingId} className="sr-only">
        {label}
      </h2>
      {figures.map((figure) => (
        <div key={figure.label} className="min-w-0 px-4 py-3">
          <p className="text-xs text-brand-main-400">{figure.label}</p>
          {loading ? (
            <SkelLine className="mt-2.5 mb-1.5 w-16" />
          ) : (
            <p
              className={cn(
                'mt-1 truncate text-[15px] font-medium tabular-nums',
                figure.tone ? TONE[figure.tone] : 'text-brand-main-50',
              )}
            >
              {figure.value}
            </p>
          )}
        </div>
      ))}
    </section>
  )
}

/** A titled area of a detail page, its content in a card. */
export function DetailSection({
  id,
  title,
  meta,
  action,
  bare = false,
  children,
}: {
  id: string
  title: string
  /** Short figures beside the title. */
  meta?: ReactNode
  /** A control at the right of the title row. */
  action?: ReactNode
  /** The content brings its own card (a figure strip). */
  bare?: boolean
  children: ReactNode
}) {
  return (
    <section aria-labelledby={`${id}-title`} className="min-w-0">
      <div className="mb-2.5 flex h-8 items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-2">
          <h2 id={`${id}-title`} className="text-[13px] font-medium text-brand-main-200">
            {title}
          </h2>
          {meta}
        </div>
        {action}
      </div>
      {bare ? children : <div className={cn(CARD, 'overflow-hidden')}>{children}</div>}
    </section>
  )
}
