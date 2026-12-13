import { createContext, useCallback, useRef, useState, type KeyboardEvent, type PointerEvent, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'

const { AlertDialog, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle, Button } = ui

// The console's one side panel. The terminal is the page; files and the
// server preview open beside it on demand, as a raised card inside the
// frame (the same finish as the trace and log panels), and close again.

export type ConsolePanelKind = 'files' | 'preview' | 'desktop'

/** Text tiers on the console surface: secondary copy, then meta. */
export const CONSOLE_SECONDARY = 'text-brand-main-200 light:text-brand-main-400'
export const CONSOLE_META = 'text-brand-main-400 light:text-brand-main-450'

/**
 * Where the console's status line is drawn: a full-width slot under the
 * terminal and its panel. Undefined outside the console page (the line then
 * sits under its terminal); null until the slot has mounted.
 */
export const ConsoleStatusSlot = createContext<HTMLElement | null | undefined>(undefined)

const WIDTH_KEY = (kind: ConsolePanelKind) => `es.console.panel.width.${kind}`
const DEFAULT_WIDTH: Record<ConsolePanelKind, number> = { files: 352, preview: 560, desktop: 720 }
const MIN_WIDTH = 288
/** The terminal never gets narrower than this while a panel is open. */
const TERMINAL_MIN = 384
const KEY_STEP = 32

function storedWidth(kind: ConsolePanelKind): number {
  try {
    const value = Number(localStorage.getItem(WIDTH_KEY(kind)))
    if (Number.isFinite(value) && value >= MIN_WIDTH) return value
  } catch {
    // Storage can be unavailable; the default width is fine.
  }
  return DEFAULT_WIDTH[kind]
}

export function ConsolePanel({ kind, children }: { kind: ConsolePanelKind; children: ReactNode }) {
  const shell = useRef<HTMLElement>(null)
  const drag = useRef<{ pointerId: number; origin: number; max: number } | null>(null)
  const [width, setWidth] = useState(() => storedWidth(kind))
  const [dragging, setDragging] = useState(false)

  const maxWidth = () => Math.max(MIN_WIDTH, (shell.current?.parentElement?.clientWidth ?? 0) - TERMINAL_MIN)
  const clamp = (value: number, max: number) => Math.round(Math.min(Math.max(value, MIN_WIDTH), max))

  const commit = useCallback((value: number) => {
    setWidth(value)
    try {
      localStorage.setItem(WIDTH_KEY(kind), String(value))
    } catch {
      // Not persisted; the width still holds for this visit.
    }
  }, [kind])

  // The drag writes the width straight to the element and commits once on
  // release, so the terminal refits without a React render per pixel.
  const onPointerDown = (event: PointerEvent<HTMLButtonElement>) => {
    const el = shell.current
    if (!el) return
    drag.current = { pointerId: event.pointerId, origin: el.offsetWidth + event.clientX, max: maxWidth() }
    event.currentTarget.setPointerCapture(event.pointerId)
    setDragging(true)
  }
  const onPointerMove = (event: PointerEvent<HTMLButtonElement>) => {
    const state = drag.current
    if (!state || state.pointerId !== event.pointerId || !shell.current) return
    shell.current.style.width = `${clamp(state.origin - event.clientX, state.max)}px`
  }
  const endDrag = () => {
    if (!drag.current) return
    drag.current = null
    setDragging(false)
    if (shell.current) commit(shell.current.offsetWidth)
  }
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
    event.preventDefault()
    commit(clamp(width + (event.key === 'ArrowLeft' ? KEY_STEP : -KEY_STEP), maxWidth()))
  }

  return (
    <aside
      ref={shell}
      aria-label={kind === 'files' ? 'Files' : kind === 'desktop' ? 'Desktop' : 'Server preview'}
      data-dragging={dragging || undefined}
      style={{ width }}
      className="relative my-2 mr-2 flex min-h-0 max-w-[calc(100%-24rem)] shrink-0 flex-col max-lg:absolute max-lg:inset-2 max-lg:z-10 max-lg:m-0 max-lg:w-auto! max-lg:max-w-none"
    >
      <button
        type="button"
        aria-label="Resize panel"
        title="Drag to resize, or use the left and right arrow keys"
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={endDrag}
        onLostPointerCapture={endDrag}
        onKeyDown={onKeyDown}
        className="absolute inset-y-3 -left-2 z-10 hidden w-2 cursor-ew-resize touch-none bg-transparent outline-none after:absolute after:inset-x-0.5 after:top-1/2 after:h-6 after:-translate-y-1/2 after:rounded-full after:bg-transparent after:transition-colors hover:after:bg-[var(--es-edge-strong)] focus-visible:after:bg-brand-main-400 lg:block"
      />
      {/* While dragging, the preview frame must not swallow the pointer. */}
      <div className={cn('es-raised flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg', dragging && '[&_iframe]:pointer-events-none')}>
        {children}
      </div>
    </aside>
  )
}

/** A panel's top row: what it is, its own actions, then close. */
export function ConsolePanelHeader({ title, children, onClose }: { title: string; children?: ReactNode; onClose: () => void }) {
  return (
    <header className="flex h-11 shrink-0 items-center gap-0.5 border-b border-[var(--es-edge)] pr-2 pl-4">
      <h2 className="mr-auto shrink-0 text-[13px] font-medium text-brand-main-50">{title}</h2>
      {children}
      <QuietIconButton label="Close panel" icon={<Iconify.Icon icon="lucide:x" className="size-4" />} onClick={onClose} />
    </header>
  )
}

/** One confirm for the console's destructive actions (delete a file, end a shell). */
export function ConsoleConfirm({ open, title, description, confirmLabel, pending, onConfirm, onCancel }: {
  open: boolean
  title: string
  description: string
  confirmLabel: string
  pending?: boolean
  onConfirm: () => void
  onCancel: () => void
}) {
  return (
    <AlertDialog open={open} onOpenChange={(value) => !value && !pending && onCancel()}>
      <AlertDialogContent className="sm:max-w-md">
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
          <Button variant="destructive" disabled={pending} onClick={onConfirm}>{confirmLabel}</Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
