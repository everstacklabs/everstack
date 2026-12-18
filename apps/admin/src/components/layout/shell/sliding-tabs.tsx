import type { RefObject } from 'react'
import { SLIDING_MARK, useSlidingEdges } from '@everstack/ui/hooks'
import { SUB_TAB_MARK } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'

/**
 * The mark for a hand-built tab row. The row is `relative`; its active tab
 * carries `data-tab-on`. `watch` is the active value, so a change re-measures
 * even when the attribute moves between elements React reuses.
 */
export function SlidingMark({
  rowRef,
  watch,
  variant,
  className,
}: {
  rowRef: RefObject<HTMLElement | null>
  watch?: unknown
  variant: 'pill' | 'underline'
  className?: string
}) {
  const style = useSlidingEdges(rowRef, '[data-tab-on]', watch)
  if (!style) return null
  return (
    <span
      aria-hidden
      className={cn(
        variant === 'pill' ? SUB_TAB_MARK : cn(SLIDING_MARK, 'bottom-0 h-0.5 rounded-full bg-brand-main-50'),
        className,
      )}
      style={style}
    />
  )
}
