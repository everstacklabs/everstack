import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'

/** A page's useful context, below its tabs or views. */
export function PageSummary({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div className={cn('px-4 pt-4 pb-3 text-sm font-normal text-brand-main-200 [&_strong]:font-medium [&_strong]:text-brand-main-50', className)}>
      {children}
    </div>
  )
}
