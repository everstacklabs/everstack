/**
 * Tab lists whose mark slides to the active tab with the console's
 * direction-aware motion (useSlidingEdges): the edge on the side the mark
 * travels toward leads. No motion on first paint or under reduced motion.
 *
 * - SlidingTabsList: the segmented pill (Radix Tabs). Styling lives in
 *   console-look.css under [data-slot="tabs-list"][data-sliding].
 * - UnderlineTabsList: the same Radix Tabs with an underline instead.
 * - SlidingMark: a mark for a hand-built tab row; give the active tab
 *   `data-tab-on` and pass the row's ref.
 */
import { useRef, type ComponentProps, type RefObject } from 'react'
import { ui } from '@everstack/ui'
import { SLIDING_MARK, useSlidingEdges } from '@everstack/ui/hooks'
import { cn } from '@everstack/utils/functions/cn'

const { TabsList } = ui

/**
 * The one size for segmented tabs: the list's padding and gap, and the
 * trigger's layout. Colours come from console-look.css, so neither carries
 * colour classes.
 */
export const SEGMENTED_LIST_CLASS = 'h-auto w-fit max-w-full gap-1 rounded p-1'
export const SEGMENTED_TRIGGER_CLASS = 'relative flex items-center gap-2 py-1 transition-colors'

const ACTIVE_TRIGGER = '[data-slot="tabs-trigger"][data-state="active"]'

/** Radix tabs as a segmented control whose pill slides to the active tab. */
export function SlidingTabsList({ className, children, ...props }: ComponentProps<typeof TabsList>) {
  const ref = useRef<HTMLDivElement>(null)
  const style = useSlidingEdges(ref, ACTIVE_TRIGGER)
  return (
    <TabsList ref={ref} data-sliding="" className={cn('relative', className)} {...props}>
      {style && <span aria-hidden data-slot="tabs-pill" className={cn(SLIDING_MARK, 'top-(--tab-t) h-(--tab-h)')} style={style} />}
      {children}
    </TabsList>
  )
}

/**
 * Radix tabs drawn as text over a rule, with an underline that slides to the
 * active tab. The triggers keep their own text styles; their own active
 * border, if any, should go, since the mark replaces it.
 */
export function UnderlineTabsList({ className, children, ...props }: ComponentProps<typeof TabsList>) {
  const ref = useRef<HTMLDivElement>(null)
  const style = useSlidingEdges(ref, ACTIVE_TRIGGER)
  return (
    <TabsList ref={ref} className={cn('relative', className)} {...props}>
      {children}
      {style && <UnderlineMark style={style} />}
    </TabsList>
  )
}

function UnderlineMark({ style }: { style: React.CSSProperties }) {
  return <span aria-hidden className={cn(SLIDING_MARK, 'bottom-0 h-0.5 rounded-full bg-brand-main-50')} style={style} />
}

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
        SLIDING_MARK,
        variant === 'pill'
          ? 'top-(--tab-t) h-(--tab-h) rounded-md bg-[var(--es-hover)]'
          : 'bottom-0 h-0.5 rounded-full bg-brand-main-50',
        className,
      )}
      style={style}
    />
  )
}
