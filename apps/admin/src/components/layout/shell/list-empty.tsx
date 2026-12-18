import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from '@/lib/utils'
import { RuleIcon } from '@everstack/ui/rows'

/** Empty rows stay at the same density as the reference Storage view. A list
 * inside another surface needs less vertical room but the same mark and type. */
export function ListEmpty({
  icon: Mark,
  title,
  children,
  action,
  compact = false,
}: {
  icon: LucideIcon
  title: ReactNode
  children?: ReactNode
  action?: ReactNode
  compact?: boolean
}) {
  return (
    <div
      data-slot="list-empty"
      className={cn(
        'grid w-full min-w-0 grid-cols-1 justify-items-center px-4 text-center wrap-anywhere whitespace-normal [--spacing:0.25rem] sm:px-6',
        compact ? 'py-6' : 'py-12 sm:py-16',
      )}
    >
      <RuleIcon icon={<Mark aria-hidden className="size-4" />} className="mb-3 size-9 rounded-lg" />
      <p className="max-w-full text-balance text-sm font-medium text-brand-main-50">{title}</p>
      {children && <div className="mt-1 max-w-lg text-balance text-sm font-normal text-brand-main-200">{children}</div>}
      {action && <div className="mt-4 flex max-w-full flex-wrap items-center justify-center gap-2">{action}</div>}
    </div>
  )
}
