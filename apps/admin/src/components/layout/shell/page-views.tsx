/**
 * A page's views as quiet text tabs: Saved / History, Rules / History /
 * Targets, Overview / Trends. The one switcher every page toolbar uses, so
 * the left of each row reads the same; Issues uses it for its status tabs
 * and its pane.
 *
 * One tab stop for the whole list; the arrows, Home and End move the
 * selection and the focus with it, as a tab list is expected to. `value`
 * may name no view (Metrics while a custom dashboard is open), and then the
 * first view takes the tab stop.
 *
 * The open view sits on a quiet pill that slides between views with the
 * console's direction-aware motion (see sliding-tabs).
 */
import { useRef, type ReactNode } from 'react'
import { cn } from '@everstack/utils/functions/cn'
import { SlidingMark } from './sliding-tabs'

/** A text tab: see PageViews. */
export const VIEW_TAB =
  'relative inline-flex h-7 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2 text-[13px] font-medium text-brand-main-400 outline-none transition-colors hover:text-brand-main-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] aria-selected:text-brand-main-50'

/** The tab the arrow keys move to, or null for a key the tabs ignore. */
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

export type PageView<T extends string> = {
  key: T
  label: ReactNode
  /**
   * A count after the label. Leave it out where a number says nothing; a
   * count that is 0 is still drawn, since "none here" is worth knowing.
   */
  count?: number
  /** `alert` draws the count in the danger tone (firing alerts). */
  countTone?: 'muted' | 'alert'
}

export function PageViews<T extends string>({
  label,
  tabs,
  value,
  onChange,
  idPrefix,
  panelId,
  className,
  tabClassName,
}: {
  /** The tab list's name. */
  label: string
  tabs: readonly PageView<T>[]
  /** The open view; a value that names no view selects none. */
  value: T | '' | null | undefined
  onChange: (value: T) => void
  /** With `panelId`, ties each tab to the panel it shows. */
  idPrefix?: string
  panelId?: string
  className?: string
  tabClassName?: string
}) {
  const buttons = useRef(new Map<T, HTMLButtonElement>())
  const row = useRef<HTMLDivElement>(null)
  const selected = tabs.findIndex((t) => t.key === value)
  return (
    <div
      ref={row}
      role="tablist"
      aria-label={label}
      className={cn('relative flex items-center gap-0.5 max-md:max-w-full max-md:overflow-x-auto max-md:scrollbar-hide', className)}
      onKeyDown={(e) => {
        if (e.metaKey || e.ctrlKey || e.altKey) return
        const next = tabKeyTarget(e.key, selected, tabs.length)
        const tab = next === null ? undefined : tabs[next]
        if (!tab) return
        e.preventDefault()
        buttons.current.get(tab.key)?.focus()
        if (tab.key !== value) onChange(tab.key)
      }}
    >
      <SlidingMark rowRef={row} watch={value} variant="pill" />
      {tabs.map((t, i) => {
        const on = i === selected
        return (
          <button
            key={t.key}
            ref={(el) => {
              if (el) buttons.current.set(t.key, el)
              else buttons.current.delete(t.key)
            }}
            type="button"
            role="tab"
            id={idPrefix ? `${idPrefix}-${t.key}` : undefined}
            aria-selected={on}
            data-tab-on={on || undefined}
            aria-controls={panelId}
            // Roving focus: Tab reaches the open tab, the arrows reach the rest.
            tabIndex={on || (selected < 0 && i === 0) ? 0 : -1}
            onClick={() => onChange(t.key)}
            className={cn(VIEW_TAB, tabClassName)}
          >
            <span className="inline-flex items-baseline gap-1.5">
              {t.label}
              {t.count !== undefined && (
                <span
                  className={cn(
                    'font-mono text-[11px] tabular-nums',
                    t.countTone === 'alert' ? 'text-danger' : on ? 'text-brand-main-200' : 'text-brand-main-450',
                  )}
                >
                  {t.count.toLocaleString()}
                </span>
              )}
            </span>
          </button>
        )
      })}
    </div>
  )
}
