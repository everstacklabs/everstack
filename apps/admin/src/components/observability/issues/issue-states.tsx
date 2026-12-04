import type { ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { RotateCw } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'

const { Button } = ui

/** A centred state for the list or the pane: empty, filtered to nothing, failed, unknown. */
export function IssuesPageState({
  icon,
  title,
  body,
  tone = 'neutral',
  children,
}: {
  icon: string
  title: string
  body?: ReactNode
  tone?: 'neutral' | 'danger'
  children?: ReactNode
}) {
  return (
    <div className="flex h-full min-h-[320px] flex-col items-center justify-center px-6 py-12 text-center">
      <Iconify.Icon icon={icon} className={cn('mb-3.5 size-5', tone === 'danger' ? 'text-danger' : 'text-brand-main-450')} />
      <h3 className="mb-1.5 text-sm font-medium text-brand-main-50">{title}</h3>
      {body && <p className="mb-4 max-w-md text-[13px] leading-relaxed text-brand-main-400">{body}</p>}
      {children && <div className="flex flex-wrap items-center justify-center gap-2">{children}</div>}
    </div>
  )
}

export function IssuesErrorState({
  title,
  error,
  onRetry,
  children,
}: {
  title: string
  error?: Error | null
  onRetry: () => void
  /** Further actions beside Retry: the split view's way out of a failed issue. */
  children?: ReactNode
}) {
  return (
    <IssuesPageState
      icon="lucide:circle-alert"
      tone="danger"
      title={title}
      body={error?.message ? <span className="font-mono text-xs">{error.message}</span> : 'The request failed.'}
    >
      <Button variant="outline" size="sm" className="h-8 gap-1.5" onClick={onRetry}>
        <RotateCw className="size-3.5" />
        Retry
      </Button>
      {children}
    </IssuesPageState>
  )
}

/** Row placeholders shaped like the issue list, shown until the first page loads. */
export function IssuesListSkeleton({ rows = 9 }: { rows?: number }) {
  return (
    <div className="px-1.5 py-1" aria-busy="true" aria-label="Loading issues">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex items-start gap-3.5 py-2.5 pr-2.5 pl-3">
          <div className="min-w-0 flex-1 space-y-2">
            <div className="h-3.5 animate-pulse rounded bg-[var(--es-skel)]" style={{ width: `${72 - (i % 4) * 11}%` }} />
            <div className="h-3 w-2/5 animate-pulse rounded bg-[var(--es-skel)]" />
          </div>
          <div className="h-3.5 w-7 animate-pulse rounded bg-[var(--es-skel)]" />
        </div>
      ))}
    </div>
  )
}
