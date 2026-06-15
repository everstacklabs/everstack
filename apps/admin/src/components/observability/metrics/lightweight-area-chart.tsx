import { useEffect, useRef } from 'react'
import dayjs from 'dayjs'
import {
  ColorType,
  CrosshairMode,
  LineSeries,
  LineStyle,
  LineType,
  createChart,
  type IChartApi,
  type ISeriesApi,
  type MouseEventParams,
  type UTCTimestamp,
} from 'lightweight-charts'
import type { MetricPoint } from './format'
import { shiftPreviousSeries } from './format'

// Chart chrome, matched to the recharts cards for visual consistency.
const GRID = 'rgba(255,255,255,0.08)'
const BORDER = 'rgba(255,255,255,0.12)'
const AXIS = 'rgba(255,255,255,0.4)'
const PREVIOUS = 'rgba(255,255,255,0.38)'

// Canvas cannot read CSS variables, and our brand token resolves to oklch(),
// which lightweight-charts' color parser does not understand. Resolve the
// token, then paint it and read back the pixel so we always hand the chart a
// plain rgb()/rgba() string regardless of the source color space.
function resolveColor(color: string): string {
  if (typeof window === 'undefined') return color
  let value = color
  const match = color.match(/^var\((--[^)]+)\)$/)
  if (match) {
    value =
      getComputedStyle(document.documentElement)
        .getPropertyValue(match[1])
        .trim() || color
  }
  const canvas = document.createElement('canvas')
  canvas.width = 1
  canvas.height = 1
  const ctx = canvas.getContext('2d')
  if (!ctx) return value
  ctx.fillStyle = value
  ctx.fillRect(0, 0, 1, 1)
  const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data
  if (r === 0 && g === 0 && b === 0 && a === 0) return value
  return `rgb(${r}, ${g}, ${b})`
}

function toSeries(points: MetricPoint[]): { time: UTCTimestamp; value: number }[] {
  const seen = new Set<number>()
  const out: { time: UTCTimestamp; value: number }[] = []
  for (const p of [...points].sort((a, b) => a.timestamp - b.timestamp)) {
    const time = Math.floor(p.timestamp / 1000)
    if (seen.has(time)) continue
    seen.add(time)
    out.push({ time: time as UTCTimestamp, value: p.value })
  }
  return out
}

export function LightweightAreaChart({
  data,
  previousData = [],
  color,
  height = 252,
  timeFmt,
  yFormatter,
  tooltipFormatter,
  currentStart,
  previousStart,
  onPointClick,
}: {
  data: MetricPoint[]
  previousData?: MetricPoint[]
  color: string
  height?: number
  timeFmt: string
  yFormatter: (value: number) => string
  tooltipFormatter: (value: number) => string
  currentStart?: string
  previousStart?: string
  onPointClick?: (timestampMs: number) => void
}) {
  const containerRef = useRef<HTMLDivElement>(null)
  const tooltipRef = useRef<HTMLDivElement>(null)
  const chartRef = useRef<IChartApi | null>(null)
  const seriesRef = useRef<ISeriesApi<'Line'> | null>(null)
  const prevRef = useRef<ISeriesApi<'Line'> | null>(null)
  const animatedRef = useRef(false)
  const animFrameRef = useRef<number | null>(null)
  const pointCountRef = useRef(0)

  // Latest formatters/callbacks, read by the imperative chart without
  // forcing a chart rebuild on every render.
  const fmt = useRef({ timeFmt, yFormatter, tooltipFormatter, onPointClick })
  fmt.current = { timeFmt, yFormatter, tooltipFormatter, onPointClick }

  // Create the chart once.
  useEffect(() => {
    const container = containerRef.current
    if (!container) return

    const chart = createChart(container, {
      width: container.clientWidth || container.getBoundingClientRect().width || 600,
      height,
      layout: {
        background: { type: ColorType.Solid, color: 'transparent' },
        textColor: AXIS,
        fontSize: 10,
        attributionLogo: false,
      },
      grid: {
        vertLines: { color: GRID, style: LineStyle.Dashed },
        horzLines: { color: GRID, style: LineStyle.Dashed },
      },
      rightPriceScale: {
        borderVisible: true,
        borderColor: BORDER,
      },
      timeScale: {
        borderVisible: true,
        borderColor: BORDER,
        timeVisible: true,
        secondsVisible: false,
        // Span the data edge to edge: no trailing offset and pin the first
        // and last points to the canvas edges.
        rightOffset: 0,
        fixLeftEdge: true,
        fixRightEdge: true,
        lockVisibleTimeRangeOnResize: true,
        tickMarkFormatter: (time: number) =>
          dayjs(time * 1000).format(fmt.current.timeFmt),
      },
      crosshair: {
        mode: CrosshairMode.Normal,
        vertLine: { color: AXIS, width: 1, style: LineStyle.Solid, labelVisible: false },
        horzLine: { color: AXIS, width: 1, style: LineStyle.Dashed, labelVisible: false },
      },
      localization: {
        priceFormatter: (v: number) => fmt.current.yFormatter(v),
      },
      handleScroll: false,
      handleScale: false,
    })
    chartRef.current = chart

    const resolved = resolveColor(color)
    seriesRef.current = chart.addSeries(LineSeries, {
      color: resolved,
      lineWidth: 2,
      lineType: LineType.Curved,
      priceLineVisible: false,
      lastValueVisible: false,
      crosshairMarkerVisible: true,
      crosshairMarkerRadius: 4,
      crosshairMarkerBorderColor: '#ffffff',
      crosshairMarkerBackgroundColor: resolved,
      crosshairMarkerBorderWidth: 2,
      pointMarkersVisible: true,
      pointMarkersRadius: 2,
    })

    // Floating tooltip driven by the crosshair.
    const tooltip = tooltipRef.current
    chart.subscribeCrosshairMove((param: MouseEventParams) => {
      if (!tooltip) return
      const point = param.point
      if (
        !param.time ||
        !point ||
        point.x < 0 ||
        point.y < 0 ||
        point.x > container.clientWidth ||
        point.y > height
      ) {
        tooltip.style.display = 'none'
        return
      }
      const datum = seriesRef.current
        ? (param.seriesData.get(seriesRef.current) as { value?: number } | undefined)
        : undefined
      if (!datum || datum.value === undefined) {
        tooltip.style.display = 'none'
        return
      }
      const ts = (param.time as number) * 1000
      tooltip.innerHTML = `<div class="text-[10px] text-white/50">${dayjs(ts).format('MMM D, YYYY HH:mm')}</div><div class="font-mono text-white">${fmt.current.tooltipFormatter(datum.value)}</div>`
      tooltip.style.display = 'block'
      const left = Math.min(point.x + 12, container.clientWidth - 140)
      tooltip.style.left = `${Math.max(8, left)}px`
      tooltip.style.top = `${Math.max(8, point.y - 8)}px`
    })

    chart.subscribeClick((param: MouseEventParams) => {
      if (param.time && fmt.current.onPointClick) {
        fmt.current.onPointClick((param.time as number) * 1000)
      }
    })

    // Keep width in sync. The observer fires once on observe() with the
    // current size, which also repairs a zero-width-at-mount race in flex/
    // grid layouts (the static autoSize option did not catch this reliably).
    const applyWidth = () => {
      const width = Math.floor(
        container.clientWidth || container.getBoundingClientRect().width,
      )
      if (width > 0) {
        chart.applyOptions({ width })
        // Re-pin the data span to the canvas edges after a resize.
        if (pointCountRef.current > 1) {
          chart
            .timeScale()
            .setVisibleLogicalRange({ from: 0, to: pointCountRef.current - 1 })
        }
      }
    }
    const observer = new ResizeObserver(applyWidth)
    observer.observe(container)
    const raf = requestAnimationFrame(applyWidth)

    return () => {
      cancelAnimationFrame(raf)
      observer.disconnect()
      chart.remove()
      chartRef.current = null
      seriesRef.current = null
      prevRef.current = null
    }
    // height/color are stable per card; data flows through the effect below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [color, height])

  // Update series data without rebuilding the chart.
  useEffect(() => {
    const chart = chartRef.current
    const series = seriesRef.current
    if (!chart || !series) return

    const full = toSeries(data)
    pointCountRef.current = full.length

    // Pin the first/last point to the canvas edges (no half-bar margin).
    const pinRange = () => {
      if (full.length > 1) {
        chart.timeScale().setVisibleLogicalRange({ from: 0, to: full.length - 1 })
      } else {
        chart.timeScale().fitContent()
      }
    }

    const shifted = shiftPreviousSeries(previousData, currentStart, previousStart)
    if (shifted.length > 0) {
      if (!prevRef.current) {
        prevRef.current = chart.addSeries(LineSeries, {
          color: PREVIOUS,
          lineWidth: 1,
          lineStyle: LineStyle.Dashed,
          priceLineVisible: false,
          lastValueVisible: false,
          crosshairMarkerVisible: false,
        })
      }
      prevRef.current.setData(toSeries(shifted))
    } else if (prevRef.current) {
      chart.removeSeries(prevRef.current)
      prevRef.current = null
    }

    if (animFrameRef.current) cancelAnimationFrame(animFrameRef.current)

    // Animate a left-to-right draw on first load only; later refetches just
    // update in place so the chart does not re-animate every minute. Whitespace
    // points hold the axes steady while the line reveals, and a fixed price
    // range keeps the y-axis from jumping mid-reveal.
    if (!animatedRef.current && full.length > 1) {
      animatedRef.current = true
      const values = full.map((p) => p.value)
      const minValue = Math.min(...values, 0)
      const maxValue = Math.max(...values)
      series.applyOptions({
        autoscaleInfoProvider: () => ({ priceRange: { minValue, maxValue } }),
      })
      series.setData(full.map((p) => ({ time: p.time })))
      pinRange()
      const duration = 650
      let startedAt: number | null = null
      const step = (now: number) => {
        if (startedAt === null) startedAt = now
        const t = Math.min(1, (now - startedAt) / duration)
        const eased = 1 - Math.pow(1 - t, 3)
        const k = Math.max(1, Math.round(eased * full.length))
        series.setData([
          ...full.slice(0, k),
          ...full.slice(k).map((p) => ({ time: p.time })),
        ])
        if (t < 1) {
          animFrameRef.current = requestAnimationFrame(step)
        } else {
          series.setData(full)
          series.applyOptions({ autoscaleInfoProvider: undefined })
          pinRange()
        }
      }
      animFrameRef.current = requestAnimationFrame(step)
    } else {
      series.setData(full)
      pinRange()
    }

    return () => {
      if (animFrameRef.current) cancelAnimationFrame(animFrameRef.current)
    }
  }, [data, previousData, currentStart, previousStart])

  return (
    <div className="relative w-full" style={{ height }}>
      <div ref={containerRef} className="w-full" style={{ height }} />
      <div
        ref={tooltipRef}
        className="pointer-events-none absolute z-10 hidden rounded border border-brand-main-600 bg-brand-main-900/95 p-2 text-xs shadow-xl"
      />
    </div>
  )
}
