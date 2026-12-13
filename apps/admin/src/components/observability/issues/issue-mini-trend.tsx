import { useMemo, useRef, useState } from 'react'
import { formatBucketDay, formatBucketTime } from '@/components/observability/metrics/buckets'
import { formatCount } from '@/components/observability/metrics/format'
import { rebucket } from './model'

type Hover = { idx: number; x: number; y: number }

// Bars split the window evenly, so they do not always fall on clock
// boundaries: the hover says where each one starts and ends, in the viewer's zone.
function bucketSpan(start: number, stepMs: number): string {
  const end = start + stepMs
  const startDay = formatBucketDay(start)
  const endDay = formatBucketDay(end)
  const head = `${startDay}, ${formatBucketTime(start)}`
  return startDay === endDay ? `${head} - ${formatBucketTime(end)}` : `${head} - ${endDay}, ${formatBucketTime(end)}`
}

const INK_30 = 'color-mix(in srgb, var(--color-brand-main-50) 30%, transparent)'
const INK_60 = 'color-mix(in srgb, var(--color-brand-main-50) 60%, transparent)'
const INK_14 = 'color-mix(in srgb, var(--color-brand-main-50) 14%, transparent)'

/**
 * The small trend beside the impact line: the window's events in at most 24
 * bars, oldest first. An empty bucket is a one pixel tick, so a single event
 * in a quiet day still reads as "once, then". Colour only where it means
 * something: red for the bars of a spike, violet for an issue that is new.
 * Hovering a bar gives its span and count.
 */
export function IssueMiniTrend({
  counts,
  from,
  to,
  tone = 'neutral',
  width = 168,
  height = 22,
}: {
  /** The server's zero-filled trend across the window, oldest first. */
  counts: readonly number[]
  from: Date
  to: Date
  tone?: 'neutral' | 'spiking' | 'new'
  width?: number
  height?: number
}) {
  const ref = useRef<HTMLDivElement>(null)
  const [hover, setHover] = useState<Hover | null>(null)

  const { data, bars, colW, bucketMs } = useMemo(() => {
    const values = rebucket(counts, 24)
    if (!values.length) return { data: values, bars: [], colW: 0, bucketMs: 0 }
    const max = Math.max(1, ...values)
    const col = width / values.length
    // A spike is what stands clear of the window's earlier level.
    const early = values.slice(0, Math.max(1, Math.floor((values.length * 2) / 3)))
    const base = early.reduce((a, b) => a + b, 0) / early.length
    const out = values.map((v, i) => {
      const h = v > 0 ? Math.max(3, (v / max) * height) : 1
      const fill =
        v <= 0
          ? INK_14
          : tone === 'spiking' && v > base * 2
            ? 'var(--color-danger-solid)'
            : tone === 'new'
              ? INK_60
              : INK_30
      return { x: i * col + 1, y: height - h, w: Math.max(1, col - 2), h, fill }
    })
    return { data: values, bars: out, colW: col, bucketMs: (to.getTime() - from.getTime()) / values.length }
  }, [counts, width, height, from, to, tone])

  if (!bars.length) return <div style={{ width, height }} aria-hidden />

  const onMove = (e: React.MouseEvent) => {
    const rect = ref.current?.getBoundingClientRect()
    if (!rect) return
    const i = Math.min(data.length - 1, Math.max(0, Math.floor((e.clientX - rect.left) / colW)))
    setHover({ idx: i, x: e.clientX, y: rect.top })
  }

  return (
    <div
      ref={ref}
      className="relative shrink-0"
      style={{ width, height }}
      onMouseMove={onMove}
      onMouseLeave={() => setHover(null)}
    >
      <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} className="block" role="img" aria-label="Events across the window">
        {bars.map((b, i) => (
          <rect key={i} x={b.x} y={b.y} width={b.w} height={b.h} rx={1} fill={b.fill} opacity={hover && hover.idx !== i ? 0.6 : 1} />
        ))}
      </svg>
      {hover && (
        <div
          className="es-floating pointer-events-none fixed z-50 -translate-x-1/2 -translate-y-full rounded-md px-2 py-1 text-xs whitespace-nowrap"
          style={{ left: hover.x, top: hover.y - 6 }}
        >
          {bucketMs > 0 && <div className="text-brand-main-400">{bucketSpan(from.getTime() + hover.idx * bucketMs, bucketMs)}</div>}
          <div className="font-mono text-brand-main-50">
            {formatCount(data[hover.idx] ?? 0)} {data[hover.idx] === 1 ? 'event' : 'events'}
          </div>
        </div>
      )}
    </div>
  )
}
