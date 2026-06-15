import dayjs from 'dayjs'
import { Info } from 'lucide-react'
import { ui, recharts } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { LightweightAreaChart } from './lightweight-area-chart'
import { formatDelta, type MetricPoint, shiftPreviousSeries } from './format'

const { Card, CardContent, Badge, Tooltip: InfoTooltip } = ui
const {
  AreaChart,
  Area,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} = recharts

export function KpiChartCard({
  title,
  info,
  value,
  delta,
  data,
  previousData = [],
  color,
  syncId = 'metrics-board',
  height = 168,
  large = false,
  timeFmt,
  yFormatter,
  tooltipFormatter,
  currentStart,
  previousStart,
  onPointClick,
  engine = 'lightweight',
}: {
  title: string
  info?: string
  value: string
  delta?: number
  data: MetricPoint[]
  previousData?: MetricPoint[]
  color: string
  syncId?: string
  height?: number
  large?: boolean
  timeFmt: string
  yFormatter: (value: number) => string
  tooltipFormatter: (value: number) => string
  currentStart?: string
  previousStart?: string
  onPointClick?: (timestamp: number) => void
  engine?: 'recharts' | 'lightweight'
}) {
  const shiftedPrevious = shiftPreviousSeries(
    previousData,
    currentStart,
    previousStart,
  )
  const gradientId = `metric-${title.replace(/[^a-z0-9]/gi, '-').toLowerCase()}`
  const isUp = (delta ?? 0) > 0
  const isDown = (delta ?? 0) < 0

}
