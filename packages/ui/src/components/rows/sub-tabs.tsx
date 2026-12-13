import * as Tabs from '@radix-ui/react-tabs'
import { useId, useRef, type ComponentProps, type ReactNode } from 'react'
import { SLIDING_MARK, useSlidingEdges } from '../../hooks/use-sliding-edges.js'
import { cn } from '../../lib/utils.js'

// View navigation, form choices and Radix tab panels share one visual treatment.
// Keep the strip on one line so its leading and trailing edges always travel
// horizontally, even in a narrow sheet.
export const SUB_TAB_ROW =
  'relative flex min-w-0 max-w-full items-center gap-0.5 overflow-x-auto overscroll-x-contain scrollbar-hide'
export const SUB_TAB =
  'relative inline-flex h-7 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-md px-2 text-[13px] font-medium text-brand-main-400 outline-none transition-colors hover:text-brand-main-100 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--es-focus)] aria-selected:text-brand-main-50 aria-checked:text-brand-main-50 disabled:pointer-events-none disabled:opacity-50 motion-reduce:transition-none'
export const SUB_TAB_MARK = cn(SLIDING_MARK, 'top-(--tab-t) h-(--tab-h) rounded-md bg-[var(--es-hover)]')

/** Use with the ordinary Tabs root and content. Radix handles keyboard
 * navigation and the relationships between tabs and panels. */
export function SlidingTabsList({ className, children, ...props }: ComponentProps<typeof Tabs.List>) {
  const ref = useRef<HTMLDivElement>(null)
  const style = useSlidingEdges(ref, '[role="tab"][data-state="active"]')
  return (
    <Tabs.List ref={ref} data-sub-tabs="" className={cn(SUB_TAB_ROW, 'w-fit', className)} {...props}>
      {style && <span aria-hidden className={SUB_TAB_MARK} style={style} />}
      {children}
    </Tabs.List>
  )
}

export function SlidingTabsTrigger({ className, ...props }: ComponentProps<typeof Tabs.Trigger>) {
  return <Tabs.Trigger className={cn(SUB_TAB, className)} {...props} />
}

export function tabKeyTarget(key: string, index: number, count: number): number | null {
  if (count <= 0) return null
  switch (key) {
    case 'ArrowRight':
      return (index + 1) % count
    case 'ArrowLeft':
      return (Math.max(index, 0) - 1 + count) % count
    case 'Home':
      return 0
    case 'End':
      return count - 1
    default:
      return null
  }
}

type Choice<T> = {
  value: T
  label: ReactNode
  icon?: ReactNode
  disabled?: boolean
  title?: string
}

/** Mutually exclusive values, not panels. Keep one tab stop and skip disabled
 * choices. The label is real text so it can be masked by session replay. */
export function Segmented<T extends string | number>({
  label,
  value,
  options,
  onChange,
  disabled,
  className,
  optionClassName,
}: {
  label: string
  value: T
  options: readonly Choice<T>[]
  onChange: (value: T) => void
  disabled?: boolean
  className?: string
  optionClassName?: string
}) {
  const labelId = useId()
  const row = useRef<HTMLSpanElement>(null)
  const style = useSlidingEdges(row, '[data-tab-on]', value)
  const enabled = options.filter((o) => !o.disabled)
  const selected = enabled.findIndex((o) => o.value === value)
  return (
    <span
      ref={row}
      data-sub-tabs=""
      role="radiogroup"
      aria-labelledby={labelId}
      className={cn(SUB_TAB_ROW, 'w-fit', className)}
      onKeyDown={(event) => {
        if (disabled || event.metaKey || event.ctrlKey || event.altKey) return
        const key = event.key === 'ArrowUp' ? 'ArrowLeft' : event.key === 'ArrowDown' ? 'ArrowRight' : event.key
        const next = tabKeyTarget(key, selected, enabled.length)
        if (next === null) return
        event.preventDefault()
        const button = event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]:enabled')[next]
        button?.focus({ preventScroll: true })
        if (next !== selected) button?.click()
      }}
    >
      <span id={labelId} className="sr-only">{label}</span>
      {style && <span aria-hidden className={SUB_TAB_MARK} style={style} />}
      {options.map((option) => {
        const active = option.value === value
        return (
          <button
            key={option.value}
            type="button"
            role="radio"
            title={option.title}
            aria-checked={active}
            data-tab-on={active || undefined}
            disabled={disabled || option.disabled}
            tabIndex={option === enabled[Math.max(0, selected)] ? 0 : -1}
            onClick={() => onChange(option.value)}
            className={cn(SUB_TAB, '[&_svg:not([class*="size-"])]:size-3.5', optionClassName)}
          >
            {option.icon}
            {option.label}
          </button>
        )
      })}
    </span>
  )
}
