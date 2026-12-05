/**
 * Hover intent for the log peek. The card opens after a short rest on a
 * row, moves straight to the next row once open, stays while the pointer is
 * on it (so its buttons can be used), and closes on scroll or Escape. It
 * sits just under the row, from the list's left edge, or above the row when
 * there is no room below.
 */
import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { LogPeek } from './log-peek'

const OPEN_DELAY = 350
const CLOSE_DELAY = 150
const GAP = 4
const EDGE = 12

type Open = { log: RequestLog; rect: DOMRect }

export function useLogPeek() {
  const [open, setOpen] = useState<Open | null>(null)
  const openTimer = useRef<number | undefined>(undefined)
  const closeTimer = useRef<number | undefined>(undefined)
  const cardRef = useRef<HTMLDivElement>(null)
  const isOpen = useRef(false)
  isOpen.current = open !== null

  const clear = () => {
    window.clearTimeout(openTimer.current)
    window.clearTimeout(closeTimer.current)
  }
  const close = useCallback(() => {
    clear()
    setOpen(null)
  }, [])

  const onRowEnter = useCallback((log: RequestLog, el: HTMLElement) => {
    clear()
    const show = () => setOpen({ log, rect: el.getBoundingClientRect() })
    if (isOpen.current) show()
    else openTimer.current = window.setTimeout(show, OPEN_DELAY)
  }, [])

  const onRowLeave = useCallback(() => {
    window.clearTimeout(openTimer.current)
    closeTimer.current = window.setTimeout(() => setOpen(null), CLOSE_DELAY)
  }, [])

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && close()
    window.addEventListener('scroll', close, true)
    window.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('scroll', close, true)
      window.removeEventListener('keydown', onKey)
    }
  }, [open, close])

  useEffect(() => clear, [])

  // Place before paint: under the row, or above it when it would run off.
  useLayoutEffect(() => {
    const card = cardRef.current
    if (!open || !card) return
    const h = card.offsetHeight
    const below = open.rect.bottom + GAP
    const top =
      below + h <= window.innerHeight - EDGE
        ? below
        : Math.max(EDGE, open.rect.top - GAP - h)
    card.style.top = `${top}px`
    card.style.left = `${Math.max(EDGE, open.rect.left + 16)}px`
    card.style.visibility = 'visible'
  }, [open])

  const render = () =>
    open &&
    createPortal(
      <div
        ref={cardRef}
        role="dialog"
        aria-label="Log preview"
        className="fixed z-50"
        style={{ visibility: 'hidden', top: 0, left: 0 }}
        onMouseEnter={() => window.clearTimeout(closeTimer.current)}
        onMouseLeave={onRowLeave}
      >
        <LogPeek log={open.log} />
      </div>,
      document.body,
    )

  return { peekedId: open?.log.correlationId, onRowEnter, onRowLeave, close, render }
}
