/**
 * The panel that opens beside a sidebar row: the row stays one line and the
 * detail lives here. It opens after a short hover, or when the row gets
 * keyboard focus, and stays open while the pointer is over it, so its links
 * and buttons can be used. One panel is open at a time; moving from one row
 * to the next opens the next at once.
 *
 * Touch has no hover: on a phone the rows are plain links and the panel
 * never opens.
 */
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { cn } from '@/lib/utils'

const { Popover, PopoverAnchor, PopoverContent } = ui

const OPEN_DELAY = 320
const CLOSE_DELAY = 140
/** After a panel closes, the next row's panel opens without waiting. */
const WARM_WINDOW = 400

let closeOpenPanel: (() => void) | null = null
let lastClosedAt = 0

export const PANEL_CLASS =
  'w-72 rounded-lg border-0 bg-[var(--es-raised-bg)] p-3 text-brand-main-50 shadow-[var(--es-shadow-floating)] light:bg-[var(--es-raised-bg)] light:text-brand-main-50'

export function HoverPanel({
  panel,
  children,
  disabled,
  className,
  sideOffset = 10,
}: {
  panel: ReactNode
  children: ReactNode
  disabled?: boolean
  className?: string
  sideOffset?: number
}) {
  const [open, setOpen] = useState(false)
  const timer = useRef<number | null>(null)

  const clear = () => {
    if (timer.current !== null) {
      window.clearTimeout(timer.current)
      timer.current = null
    }
  }

  const close = useCallback(() => {
    clear()
    setOpen((was) => {
      if (was) lastClosedAt = Date.now()
      return false
    })
  }, [])

  const show = useCallback(() => {
    clear()
    if (closeOpenPanel && closeOpenPanel !== close) closeOpenPanel()
    closeOpenPanel = close
    setOpen(true)
  }, [close])

  const scheduleOpen = () => {
    clear()
    const warm =
      Date.now() - lastClosedAt < WARM_WINDOW ||
      (closeOpenPanel !== null && closeOpenPanel !== close)
    if (warm) show()
    else timer.current = window.setTimeout(show, OPEN_DELAY)
  }
  const scheduleClose = () => {
    clear()
    timer.current = window.setTimeout(close, CLOSE_DELAY)
  }

  useEffect(
    () => () => {
      clear()
      if (closeOpenPanel === close) closeOpenPanel = null
    },
    [close],
  )

  if (disabled) return <>{children}</>

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (!next) close()
      }}
    >
      <PopoverAnchor asChild>
        <div
          className={className}
          onPointerEnter={(e) => e.pointerType === 'mouse' && scheduleOpen()}
          onPointerLeave={(e) => e.pointerType === 'mouse' && scheduleClose()}
          onPointerDown={close}
          onFocus={(e) => {
            if ((e.target as HTMLElement).matches?.(':focus-visible')) show()
          }}
          onBlur={(e) => {
            // Moving focus into the panel keeps it open.
            const next = e.relatedTarget as Node | null
            if (
              next &&
              document.querySelector('[data-hover-panel]')?.contains(next)
            )
              return
            scheduleClose()
          }}
        >
          {children}
        </div>
      </PopoverAnchor>
      <PopoverContent
        data-hover-panel=""
        side="right"
        align="start"
        sideOffset={sideOffset}
        collisionPadding={12}
        onOpenAutoFocus={(e) => e.preventDefault()}
        onCloseAutoFocus={(e) => e.preventDefault()}
        onPointerEnter={(e) =>
          e.pointerType === 'mouse' && (clear(), undefined)
        }
        onPointerLeave={(e) => e.pointerType === 'mouse' && scheduleClose()}
        onBlur={(e) => {
          const next = e.relatedTarget as Node | null
          if (next && (e.currentTarget as HTMLElement).contains(next)) return
          scheduleClose()
        }}
        className={cn(PANEL_CLASS)}
      >
        <div
          onClick={(e) =>
            (e.target as HTMLElement).closest('a,button') && close()
          }
        >
          {panel}
        </div>
      </PopoverContent>
    </Popover>
  )
}

/** Header row of a panel: an icon tile or mark, the name, and an optional chip at the right. */
export function PanelHeader({
  lead,
  title,
  chip,
}: {
  lead?: ReactNode
  title: ReactNode
  chip?: ReactNode
}) {
  return (
    <div className="flex items-center gap-2.5">
      {lead}
      <span className="min-w-0 flex-1 truncate font-head text-base font-semibold text-brand-main-50">
        {title}
      </span>
      {chip}
    </div>
  )
}

/** Label and value pairs, values in mono. */
export function PanelFacts({
  facts,
}: {
  facts: Array<[string, ReactNode, ('bad' | 'warn')?]>
}) {
  if (facts.length === 0) return null
  return (
    <dl className="mt-3 grid gap-1.5 text-sm">
      {facts.map(([k, v, tone]) => (
        <div key={k} className="flex items-baseline justify-between gap-3">
          <dt className="text-brand-main-400">{k}</dt>
          <dd
            className={cn(
              'min-w-0 truncate text-right font-mono text-xs text-brand-main-50',
              tone === 'bad' && 'text-[var(--es-bad)]',
              tone === 'warn' && 'text-[var(--es-warn)]',
            )}
          >
            {v}
          </dd>
        </div>
      ))}
    </dl>
  )
}

export function PanelText({ children }: { children: ReactNode }) {
  return (
    <p className="mt-2 text-sm leading-relaxed text-brand-main-300">
      {children}
    </p>
  )
}

export function PanelActions({ children }: { children: ReactNode }) {
  return (
    <div className="mt-3 flex flex-wrap items-center gap-1.5">{children}</div>
  )
}
