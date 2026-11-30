import type { ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { RotateCw } from 'lucide-react'

const { Button } = ui

/** A centred page-level state: empty, filtered to nothing, failed, unknown. */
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
      <div
        className={
          tone === 'danger'
            ? 'mb-4 rounded border border-danger-border bg-danger-surface p-3'
            : 'mb-4 rounded border border-brand-main-700 bg-brand-main-800/60 p-3'
        }
      >
        <Iconify.Icon
          icon={icon}
          className={tone === 'danger' ? 'size-6 text-danger' : 'size-6 text-white/40 light:text-black/40'}
        />
      </div>
      <h3 className="mb-1.5 text-sm font-medium text-white/90 light:text-black/90">{title}</h3>
      {body && <p className="mb-4 max-w-md text-sm leading-relaxed text-white/45 light:text-black/45">{body}</p>}
      {children && <div className="flex items-center gap-2">{children}</div>}
    </div>
  )
}

export function IssuesErrorState({ title, error, onRetry }: { title: string; error?: Error | null; onRetry: () => void }) {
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
    </IssuesPageState>
  )
}

/** Row placeholders shaped like the issue list, shown until the first page loads. */
export function IssuesListSkeleton({ rows = 10 }: { rows?: number }) {
  return (
    <div className="divide-y divide-brand-main-800/60" aria-busy="true" aria-label="Loading issues">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex items-center gap-4 px-4 py-3.5">
          <div className="flex-1 space-y-2">
            <div className="h-3 w-2/3 animate-pulse rounded bg-brand-main-700/70" />
            <div className="h-2.5 w-1/3 animate-pulse rounded bg-brand-main-800" />
          </div>
          <div className="h-3 w-16 animate-pulse rounded bg-brand-main-800" />
          <div className="h-7 w-40 animate-pulse rounded bg-brand-main-800" />
          <div className="h-4 w-10 animate-pulse rounded bg-brand-main-800" />
        </div>
      ))}
    </div>
  )
}
