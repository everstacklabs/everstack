/**
 * Request volume across the window, errors stacked in red, drawn from the
 * logs already loaded (the list's own data, so the bars and the rows always
 * agree). Dragging across it zooms the page to that span: a custom range,
 * paused, which the URL keeps.
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import dayjs from 'dayjs'
import { cn } from '@everstack/utils/functions/cn'

export type TimelinePoint = { t: number; error: boolean }

/** About one bar per 9px: 4-5px bars with an equal gap. */
const PX_PER_BAR = 9
const MIN_BARS = 24
const MAX_BARS = 180

function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null)
  const [width, setWidth] = useState(0)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const ro = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  return { ref, width }
}

function tickFormat(spanMs: number) {
  if (spanMs <= 2 * 60_000) return 'HH:mm:ss'
  if (spanMs <= 36 * 3_600_000) return 'HH:mm'
  return 'MMM D'
}

export function LogTimeline({
  points,
  from,
  to,
  isLive,
  partial,
  onZoom,
  noun = ['request', 'requests'],
}: {
  points: TimelinePoint[]
  /** Window start and end, epoch ms. */
  from: number
  to: number
  isLive: boolean
  /** Older requests in the window are not loaded yet. */
  partial: boolean
  onZoom: (range: { start: Date; end: Date }) => void
  /** What a bar counts, singular and plural. */
  noun?: [string, string]
}) {
  const { ref, width } = useWidth<HTMLDivElement>()
  const count = Math.max(MIN_BARS, Math.min(MAX_BARS, Math.floor(width / PX_PER_BAR) || MIN_BARS))
  const span = Math.max(1, to - from)
  const step = span / count

  const buckets = useMemo(() => {
    const out = Array.from({ length: count }, () => ({ total: 0, errors: 0 }))
    for (const p of points) {
      if (p.t < from || p.t > to) continue
      const i = Math.min(count - 1, Math.floor((p.t - from) / step))
      out[i].total++
      if (p.error) out[i].errors++
    }
    return out
  }, [points, from, to, count, step])
  const max = Math.max(1, ...buckets.map((b) => b.total))

  // Drag to zoom: fractions of the plot's width.
  const [drag, setDrag] = useState<{ a: number; b: number } | null>(null)
  const [hover, setHover] = useState<number | null>(null)
  const frac = (clientX: number) => {
    const rect = ref.current!.getBoundingClientRect()
    return Math.min(1, Math.max(0, (clientX - rect.left) / rect.width))
  }
  const finish = () => {
    if (drag && Math.abs(drag.b - drag.a) * width > 6) {
      const lo = Math.min(drag.a, drag.b)
      const hi = Math.max(drag.a, drag.b)
      onZoom({ start: new Date(from + lo * span), end: new Date(from + hi * span) })
    }
    setDrag(null)
  }

  const fmt = tickFormat(span)
  const ticks = 6
  const hovered = hover !== null ? buckets[hover] : null
  const label = (ms: number) => dayjs(ms).format(span <= 2 * 60_000 ? 'HH:mm:ss' : 'MMM D, HH:mm')
  const sel = drag ? { lo: Math.min(drag.a, drag.b), hi: Math.max(drag.a, drag.b) } : null

  return (
    <div className="shrink-0 px-4 pt-3 pb-2 es-rule-b select-none">
      <div className="mb-1.5 flex h-4 items-center justify-between text-xs text-brand-main-450">
        <span className="tabular-nums">
          {sel
            ? `${label(from + sel.lo * span)} – ${label(from + sel.hi * span)} · release to zoom`
            : hovered && hover !== null
              ? `${label(from + hover * step)} · ${hovered.total} ${hovered.total === 1 ? noun[0] : noun[1]}${hovered.errors ? `, ${hovered.errors} failed` : ''}`
              : 'Drag across the chart to zoom in'}
        </span>
        <span>
          {partial
            ? `From the ${noun[1]} loaded so far · errors in red`
            : `${noun[1][0].toUpperCase()}${noun[1].slice(1)} over time · errors in red`}
        </span>
      </div>
      <div
        ref={ref}
        className="relative h-14 cursor-crosshair touch-none"
        onPointerDown={(e) => {
          e.currentTarget.setPointerCapture(e.pointerId)
          const f = frac(e.clientX)
          setDrag({ a: f, b: f })
        }}
        onPointerMove={(e) => {
          const f = frac(e.clientX)
          if (drag) setDrag({ ...drag, b: f })
          setHover(Math.min(count - 1, Math.floor(f * count)))
        }}
        onPointerUp={finish}
        onPointerCancel={() => setDrag(null)}
        onPointerLeave={() => setHover(null)}
      >
        <div className="absolute inset-0 flex items-end" style={{ gap: `${Math.max(1, (width / count) * 0.45)}px` }}>
          {buckets.map((b, i) => {
            const h = b.total ? Math.max(6, (b.total / max) * 100) : 0
            return (
              <div
                key={i}
                className={cn(
                  'flex min-w-px flex-1 flex-col-reverse overflow-hidden rounded-t-[1.5px] transition-opacity',
                  hover !== null && hover !== i && !drag && 'opacity-60',
                )}
                style={{ height: `${h}%` }}
              >
                <span className="block bg-brand-main-400/70" style={{ flex: b.total - b.errors }} />
                {b.errors > 0 && <span className="block bg-danger-solid" style={{ flex: b.errors }} />}
              </div>
            )
          })}
        </div>
        {isLive && (
          <span aria-hidden className="pointer-events-none absolute -top-1 -right-1 bottom-0 w-px bg-gradient-to-b from-brand-secondary-500 to-transparent">
            <span className="absolute -top-1 -left-[3px] size-[7px] rounded-full bg-brand-secondary-500 shadow-[0_0_0_3px_color-mix(in_srgb,var(--color-brand-secondary-500)_30%,transparent)]" />
          </span>
        )}
        {sel && (
          <span
            aria-hidden
            className="pointer-events-none absolute -top-1 bottom-0 border-x-[1.5px] border-brand-secondary-500 bg-brand-secondary-500/15"
            style={{ left: `${sel.lo * 100}%`, width: `${(sel.hi - sel.lo) * 100}%` }}
          />
        )}
      </div>
      <div className="flex justify-between pt-1 text-[11px] text-brand-main-450 tabular-nums">
        {Array.from({ length: ticks }, (_, i) => (
          <span key={i}>{i === ticks - 1 && isLive ? 'now' : dayjs(from + (span * i) / (ticks - 1)).format(fmt)}</span>
        ))}
      </div>
    </div>
  )
}
