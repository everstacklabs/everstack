import type { LucideIcon } from 'lucide-react'
import { ListError } from '@/components/layout/shell/list-error'
import type { ReactNode } from 'react'
import { ListEmpty } from '@/components/layout/shell/list-empty'


/** A centred state for the list or the pane: empty, filtered to nothing, failed, unknown. */
export function IssuesPageState({
  icon,
  title,
  body,
  children,
}: {
  icon: LucideIcon
  title: string
  body?: ReactNode
  tone?: 'neutral' | 'danger'
  children?: ReactNode
}) {
  return (
    <ListEmpty icon={icon} title={title} action={children}>
      {body}
    </ListEmpty>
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
    <ListError title={title} error={error} onRetry={onRetry}>
      {children}
    </ListError>
  )
}

/** Row placeholders shaped like the issue list, shown until the first page loads. */
export function IssuesListSkeleton({ rows = 9 }: { rows?: number }) {
  return (
    <div className="px-1.5 py-1" aria-busy="true" aria-label="Loading issues">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex items-start gap-3.5 py-2.5 pr-2.5 pl-3">
          <div className="min-w-0 flex-1 space-y-2">
            <div className="h-3.5 rounded bg-[var(--es-skel)]" style={{ width: `${72 - (i % 4) * 11}%` }} />
            <div className="h-3 w-2/5 rounded bg-[var(--es-skel)]" />
          </div>
          <div className="h-3.5 w-7 rounded bg-[var(--es-skel)]" />
        </div>
      ))}
    </div>
  )
}
