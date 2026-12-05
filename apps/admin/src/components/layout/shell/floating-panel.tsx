import { ChevronDown, ChevronUp } from 'lucide-react'
import * as Dialog from '@radix-ui/react-dialog'
import { createContext, useContext, useRef, useState, type ComponentProps, type CSSProperties } from 'react'
import { ui } from '@everstack/ui'

export const PanelFrame = createContext<HTMLElement | null>(null)

type Props = ComponentProps<typeof ui.SheetContent> & {
  compact?: boolean
  record?: 'trace' | 'log' | 'issue' | 'score'
}

const initialWidth = { trace: '82%', log: '47.5rem', issue: '52rem', score: '42rem' }
const gutter = 8

function FrameContent({ frame, record, compact, children, style, onKeyDown, onOpenAutoFocus, onCloseAutoFocus, ...props }: Props & { frame: HTMLElement }) {
  const key = record && `es.panel.width.${record}`
  const [width, setWidth] = useState(() => {
    try {
      const saved = key && Number(localStorage.getItem(key))
      return saved && Number.isFinite(saved) && saved > 0 ? saved : undefined
    } catch { return undefined }
  })
  const content = useRef<HTMLDivElement>(null)
  const opener = useRef<HTMLElement | null>(null)
  function resize(pixels: number, persist: boolean) {
    const next = Math.min(frame.clientWidth - gutter * 2, Math.max(420, Math.round(pixels)))
    setWidth(next)
    if (persist && key) {
      try { localStorage.setItem(key, String(next)) } catch { /* Storage is optional. */ }
    }
  }
  return (
    <Dialog.Portal container={frame}>
      <Dialog.Overlay className="absolute inset-0 z-50 bg-black/20 data-[state=open]:animate-in data-[state=open]:fade-in-0 motion-reduce:animate-none" />
      <Dialog.Content
        {...props}
        data-slot="sheet-content"
        data-floating-panel={record ?? 'form'}
        ref={content}
        className="absolute inset-y-2 right-2 z-50 flex min-h-0 flex-col overflow-hidden rounded-xl border border-[var(--es-edge-strong)] bg-[var(--es-sheet-bg)] text-brand-main-50 shadow-[var(--es-shadow-floating)] outline-none [--es-sheet-bg:var(--color-brand-main-900)] light:[--es-sheet-bg:var(--color-brand-main-950)] data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:slide-in-from-right-2 duration-150 motion-reduce:animate-none w-[calc(100%-16px)] md:w-[var(--panel-width)]"
        style={{ ...style, '--panel-width': width ? width + 'px' : record ? initialWidth[record] : compact ? '28rem' : '32.5rem', maxWidth: 'calc(100% - 16px)', minWidth: 0, height: 'auto' } as CSSProperties}
        onOpenAutoFocus={(event) => {
          opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
          onOpenAutoFocus?.(event)
          if (record) {
            event.preventDefault()
            content.current?.focus({ preventScroll: true })
          }
        }}
        onCloseAutoFocus={(event) => {
          onCloseAutoFocus?.(event)
          if (!event.defaultPrevented && opener.current?.isConnected) {
            event.preventDefault()
            opener.current.focus({ preventScroll: true })
          }
        }}
        onKeyDown={(event) => {
          if (!event.currentTarget.contains(event.target as Node)) return
          onKeyDown?.(event)
          if (!event.defaultPrevented && (event.metaKey || event.ctrlKey) && event.key === 'Enter') {
            const submit = content.current?.querySelector<HTMLButtonElement>('form button[type="submit"]')
            if (submit && !submit.disabled) {
              event.preventDefault()
              submit.click()
            }
          }
        }}
      >
        {children}
        {record && (
          <button
            type="button"
            aria-label="Resize panel"
            title="Drag to resize, or use the left and right arrow keys"
            className="absolute inset-y-4 left-0 hidden w-2 cursor-ew-resize touch-none bg-transparent outline-none focus-visible:after:absolute focus-visible:after:inset-x-0.5 focus-visible:after:top-1/2 focus-visible:after:h-4 focus-visible:after:-translate-y-1/2 focus-visible:after:rounded-full focus-visible:after:bg-brand-main-400 md:block"
            onPointerDown={(event) => {
              if (event.button !== 0) return
              event.preventDefault()
              event.currentTarget.setPointerCapture(event.pointerId)
            }}
            onPointerMove={(event) => {
              if (event.currentTarget.hasPointerCapture(event.pointerId)) resize(frame.getBoundingClientRect().right - gutter - event.clientX, false)
            }}
            onPointerUp={(event) => {
              if (event.currentTarget.hasPointerCapture(event.pointerId)) {
                resize(frame.getBoundingClientRect().right - gutter - event.clientX, true)
                event.currentTarget.releasePointerCapture(event.pointerId)
              }
            }}
            onKeyDown={(event) => {
              if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
              event.preventDefault()
              resize((content.current?.offsetWidth ?? 0) + (event.key === 'ArrowLeft' ? 32 : -32), true)
            }}
          />
        )}
      </Dialog.Content>
    </Dialog.Portal>
  )
}

// Shared callers such as Add to dataset also appear outside Observability.
export function FloatingPanelContent({ side, overlayClassName, record, compact, className, ...props }: Props) {
  const frame = useContext(PanelFrame)
  if (!frame) return <ui.SheetContent side={side} overlayClassName={overlayClassName} className={className} {...props} />
  return <FrameContent frame={frame} record={record} compact={compact} {...props} />
}

export function PanelNavigation({ item, previous, next }: {
  item: string
  previous?: () => void
  next?: () => void
}) {
  return (
    <div role="group" aria-label={`${item} navigation`} className="flex shrink-0 items-center gap-1">
      <ui.Tooltip content={`Previous ${item} (K)`}>
        <ui.Button variant="outline" size="icon" className="size-7" aria-label={`Previous ${item}`} disabled={!previous} onClick={previous}>
          <ChevronUp className="size-4" />
        </ui.Button>
      </ui.Tooltip>
      <ui.Tooltip content={`Next ${item} (J)`}>
        <ui.Button variant="outline" size="icon" className="size-7" aria-label={`Next ${item}`} disabled={!next} onClick={next}>
          <ChevronDown className="size-4" />
        </ui.Button>
      </ui.Tooltip>
    </div>
  )
}
