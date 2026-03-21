import { useRef, useEffect } from 'react'
import { recharts } from '@everstack/ui'
import { useSandboxOverview, useGatewayStatus } from '@/hooks/deployments/use-sandbox'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useNavigate } from '@tanstack/react-router'
import type { SandboxOverview } from '@/server/sandbox'

const { AreaChart, Area, XAxis, YAxis, CartesianGrid, ResponsiveContainer, Tooltip } = recharts

// ─── Formatters ──────────────────────────────────────────────────────

function formatBytes(bytes: number): string {
    if (bytes === 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return `${(bytes / Math.pow(k, i)).toFixed(1)} ${sizes[i]}`
}

function formatTime(ts: number): string {
    return new Date(ts).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

// ─── Aggregate Snapshot History (from polling) ───────────────────────

interface AggregateSnapshot {
    ts: number
    cpu: number
    memoryPercent: number
    memoryUsage: number
    memoryLimit: number
    networkRx: number
    networkTx: number
    pids: number
    runningInstances: number
    blockRead: number
    blockWrite: number
}

function useAggregateHistory(overview: SandboxOverview | undefined, max = 120) {
    const historyRef = useRef<AggregateSnapshot[]>([])

    useEffect(() => {
        if (!overview || overview.runningInstances === 0) return

        const snap: AggregateSnapshot = {
            ts: Date.now(),
            cpu: overview.aggregateCpuPercent,
            memoryPercent: overview.aggregateMemoryPercent,
            memoryUsage: overview.aggregateMemoryUsage,
            memoryLimit: overview.aggregateMemoryLimit,
            networkRx: overview.aggregateNetworkRxBytes,
            networkTx: overview.aggregateNetworkTxBytes,
            pids: overview.aggregatePids,
            runningInstances: overview.runningInstances,
            blockRead: overview.aggregateBlockRead,
            blockWrite: overview.aggregateBlockWrite,
        }

        const next = [...historyRef.current, snap]
        historyRef.current = next.length > max ? next.slice(-max) : next
    }, [overview, max])

    return historyRef.current
}

// ─── Main Component ──────────────────────────────────────────────────

export function OverviewTab() {
    const { data: overview, isLoading, error } = useSandboxOverview()
    const aggregateHistory = useAggregateHistory(overview)

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/70">
                <Loader loaderText="Loading sandbox overview..." />
            </div>
        )
    }

    if (error) {
        return (
            <div className="flex-1 flex items-center justify-center text-red-400">
                Error loading overview: {error.message}
            </div>
        )
    }

    if (!overview) {
        return (
            <div className="flex-1 flex flex-col items-center justify-center pb-24">
                <div className="relative mb-6">
                    <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                    <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                        <Iconify.Icon icon="heroicons:cube-transparent" className="size-8 text-brand-secondary-400" />
                    </div>
                </div>
                <h3 className="text-base font-medium text-white mb-2">Sandbox not available</h3>
                <p className="text-sm text-white/50 max-w-sm text-center leading-relaxed">
                    Docker or Firecracker backend is required to use sandboxes.
                </p>
            </div>
        )
    }

    const usagePercent = overview.maxSandboxes > 0
        ? (overview.runningInstances / overview.maxSandboxes) * 100
        : 0

    const hasRunning = overview.runningInstances > 0

    return (
        <div className="p-4 space-y-6 overflow-y-auto">
            {/* ── Top Summary Row ────────────────────────────────────── */}
            <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                <StatCard
                    label="Running"
                    value={`${overview.runningInstances}`}
                    subtitle={`of ${overview.maxSandboxes} max`}
                />
                <StatCard
                    label="Aggregate CPU"
                    value={hasRunning ? `${overview.aggregateCpuPercent.toFixed(1)}%` : '--'}
                />
                <StatCard
                    label="Aggregate Memory"
                    value={hasRunning ? formatBytes(overview.aggregateMemoryUsage) : '--'}
                    subtitle={hasRunning ? `${overview.aggregateMemoryPercent.toFixed(1)}% of ${formatBytes(overview.aggregateMemoryLimit)}` : undefined}
                />
                <StatCard
                    label="Health"
                    value={overview.healthy ? 'Healthy' : 'Unhealthy'}
                    subtitle={`Backend: ${overview.backend}`}
                />
            </div>

            {/* ── Instance Usage Bar ─────────────────────────────────── */}
            <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4 space-y-2">
                <div className="flex items-center justify-between">
                    <h3 className="text-sm font-medium text-white/80">Instance Capacity</h3>
                    <span className="text-xs text-white/40">{overview.totalInstances} total ({overview.runningInstances} running)</span>
                </div>
                <div className="w-full bg-brand-main-700 rounded-full h-2">
                    <div
                        className={`h-2 rounded-full transition-all ${usagePercent > 80 ? 'bg-red-500' : 'bg-brand-secondary-500'}`}
                        style={{ width: `${Math.min(usagePercent, 100)}%` }}
                    />
                </div>
                <div className="flex items-center justify-between text-xs text-white/40">
                    <span>{usagePercent.toFixed(0)}% utilized</span>
                    <span>{overview.maxSandboxes - overview.runningInstances} slots available</span>
                </div>
            </div>

            {/* ── Aggregate Charts (2-column grid) ───────────────────── */}
            {hasRunning && (
                <div className="space-y-2">
                    <h3 className="text-sm font-medium text-white/80">Aggregate Monitoring</h3>
                    {aggregateHistory.length > 1 ? (
                        <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
                            <OverviewChart
                                title="CPU Usage"
                                data={aggregateHistory}
                                dataKey="cpu"
                                unit="%"
                                domain={[0, 100]}
                                strokeColor="var(--color-brand-secondary-500)"
                                fillColor="var(--color-brand-secondary-500)"
                                currentValue={`${overview.aggregateCpuPercent.toFixed(2)}%`}
                                formatTooltipValue={(v) => `${v.toFixed(1)}%`}
                            />
                            <OverviewChart
                                title="Memory Usage"
                                data={aggregateHistory}
                                dataKey="memoryPercent"
                                unit="%"
                                domain={[0, 100]}
                                strokeColor="#3b82f6"
                                fillColor="#3b82f6"
                                currentValue={`${formatBytes(overview.aggregateMemoryUsage)} / ${formatBytes(overview.aggregateMemoryLimit)}`}
                                formatTooltipValue={(_, p) =>
                                    `${formatBytes(p.memoryUsage)} / ${formatBytes(p.memoryLimit)} (${p.memoryPercent.toFixed(1)}%)`
                                }
                            />
                            <OverviewChart
                                title="Network I/O"
                                data={aggregateHistory}
                                dataKey="networkRx"
                                unit=""
                                domain={[0, 'auto']}
                                strokeColor="#facc15"
                                fillColor="#facc15"
                                secondaryDataKey="networkTx"
                                secondaryStrokeColor="#f97316"
                                currentValue={`RX ${formatBytes(overview.aggregateNetworkRxBytes)} / TX ${formatBytes(overview.aggregateNetworkTxBytes)}`}
                                formatTooltipValue={(_, p) =>
                                    `RX: ${formatBytes(p.networkRx)} · TX: ${formatBytes(p.networkTx)}`
                                }
                            />
                            <OverviewChart
                                title="Running Instances"
                                data={aggregateHistory}
                                dataKey="runningInstances"
                                unit=""
                                domain={[0, 'auto']}
                                strokeColor="#a78bfa"
                                fillColor="#a78bfa"
                                currentValue={`${overview.runningInstances} instance${overview.runningInstances !== 1 ? 's' : ''}`}
                                formatTooltipValue={(v) => `${v} instance${v !== 1 ? 's' : ''}`}
                            />
                        </div>
                    ) : (
                        <p className="text-sm text-white/30">Collecting data... charts will appear after a few polling cycles</p>
                    )}
                </div>
            )}

            {/* ── Processing Metrics ──────────────────────────────────── */}
            <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4 space-y-4">
                <h3 className="text-sm font-medium text-white/80">Processing</h3>
                <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                    <StatCard
                        label="Total Executions"
                        value={overview.totalExecutions.toLocaleString()}
                    />
                    <StatCard
                        label="Avg Duration"
                        value={overview.avgExecutionDurationMs > 0 ? `${overview.avgExecutionDurationMs.toFixed(0)}ms` : '--'}
                    />
                    <StatCard
                        label="Disk Read"
                        value={hasRunning ? formatBytes(overview.aggregateBlockRead) : '--'}
                    />
                    <StatCard
                        label="Disk Write"
                        value={hasRunning ? formatBytes(overview.aggregateBlockWrite) : '--'}
                    />
                </div>
            </div>

            {/* ── Resource Limits ──────────────────────────────────────── */}
            <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4 space-y-3">
                <h3 className="text-sm font-medium text-white/80">Resource Limits</h3>
                <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                    <div>
                        <p className="text-xs text-white/50 uppercase">Max CPU</p>
                        <p className="text-lg font-semibold text-white">{overview.maxCpu} cores</p>
                    </div>
                    <div>
                        <p className="text-xs text-white/50 uppercase">Max Memory</p>
                        <p className="text-lg font-semibold text-white">{overview.maxMemoryMb} MB</p>
                    </div>
                    <div>
                        <p className="text-xs text-white/50 uppercase">Max Sandboxes</p>
                        <p className="text-lg font-semibold text-white">{overview.maxSandboxes}</p>
                    </div>
                    <div>
                        <p className="text-xs text-white/50 uppercase">Backend</p>
                        <p className="text-lg font-semibold text-white capitalize">{overview.backend}</p>
                    </div>
                </div>
            </div>

            {/* ── Network Widget ─────────────────────────────────────── */}
            <NetworkWidget />
        </div>
    )
}

// ─── Network Widget ──────────────────────────────────────────────────

function NetworkWidget() {
    const { data: gateway } = useGatewayStatus()
    const navigate = useNavigate({ from: '/deployments/sandboxes/' })

    const goToNetwork = () => {
        navigate({ search: (prev) => ({ ...prev, tab: 'network' as const }) })
    }

    return (
        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4 space-y-3">
            <div className="flex items-center justify-between">
                <h3 className="text-sm font-medium text-white/80">Network</h3>
                <button
                    onClick={goToNetwork}
                    className="text-xs text-brand-secondary-400 hover:text-brand-secondary-300 transition-colors"
                >
                    View details &rarr;
                </button>
            </div>
            <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                <div>
                    <p className="text-xs text-white/50 uppercase">Gateway</p>
                    <div className="flex items-center gap-1.5 mt-1">
                        <span className={`size-1.5 rounded-full ${gateway?.healthy ? 'bg-green-400' : 'bg-red-400'}`} />
                        <p className="text-lg font-semibold text-white">{gateway?.healthy ? 'Healthy' : 'Down'}</p>
                    </div>
                </div>
                <div>
                    <p className="text-xs text-white/50 uppercase">Active Routes</p>
                    <p className="text-lg font-semibold text-white">{gateway?.activeRoutes ?? 0}</p>
                </div>
                <div>
                    <p className="text-xs text-white/50 uppercase">Base Domain</p>
                    <p className="text-lg font-semibold text-white truncate">{gateway?.baseDomain || '--'}</p>
                </div>
                <div>
                    <p className="text-xs text-white/50 uppercase">TLS</p>
                    <p className="text-lg font-semibold text-white">{gateway?.tlsEnabled ? 'Enabled' : 'Disabled'}</p>
                </div>
            </div>
        </div>
    )
}

// ─── Stat Card ───────────────────────────────────────────────────────

function StatCard({ label, value, subtitle }: {
    label: string
    value: string
    subtitle?: string
}) {
    return (
        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-3">
            <p className="text-xs text-white/50 mb-1">{label}</p>
            <p className="text-xl font-bold text-white truncate">{value}</p>
            {subtitle && <p className="text-[11px] text-white/30 truncate">{subtitle}</p>}
        </div>
    )
}

// ─── Chart Tooltips ──────────────────────────────────────────────────

function AggregateChartTooltip({ active, payload, formatValue }: {
    active?: boolean
    payload?: any[]
    formatValue: (value: number, point: AggregateSnapshot) => string
}) {
    if (!active || !payload?.length) return null
    const point = payload[0].payload as AggregateSnapshot
    return (
        <div className="rounded-md border border-brand-main-700 bg-brand-main-800 px-3 py-2 shadow-lg">
            <p className="text-xs text-white/50 mb-1">{formatTime(point.ts)}</p>
            <p className="text-sm font-medium text-white">{formatValue(payload[0].value, point)}</p>
        </div>
    )
}

// ─── Aggregate Area Chart ────────────────────────────────────────────

function OverviewChart({ title, data, dataKey, unit, domain, strokeColor, fillColor, secondaryDataKey, secondaryStrokeColor, currentValue, formatTooltipValue }: {
    title: string
    data: AggregateSnapshot[]
    dataKey: keyof AggregateSnapshot
    unit: string
    domain: [number | string, number | string]
    strokeColor: string
    fillColor: string
    secondaryDataKey?: keyof AggregateSnapshot
    secondaryStrokeColor?: string
    currentValue?: string
    formatTooltipValue: (value: number, point: AggregateSnapshot) => string
}) {
    const latest = data[data.length - 1]
    const currentNum = latest ? Number(latest[dataKey]) : 0
    const barPercent = unit === '%' ? currentNum : 0

    return (
        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4">
            <h4 className="text-sm font-bold text-white mb-1">{title}</h4>
            {currentValue && (
                <>
                    <p className="text-xs text-white/50 mb-2">Used: {currentValue}</p>
                    {barPercent > 0 && (
                        <div className="w-full bg-brand-main-700 rounded-full h-1.5 mb-3">
                            <div
                                className="h-1.5 rounded-full transition-all"
                                style={{ width: `${Math.min(barPercent, 100)}%`, backgroundColor: strokeColor }}
                            />
                        </div>
                    )}
                </>
            )}
            <ResponsiveContainer width="100%" height={120}>
                <AreaChart data={data} margin={{ top: 4, right: 4, left: 0, bottom: 0 }}>
                    <defs>
                        <linearGradient id={`ov-${String(dataKey)}`} x1="0" y1="0" x2="0" y2="1">
                            <stop offset="0%" stopColor={fillColor} stopOpacity={0.3} />
                            <stop offset="100%" stopColor={fillColor} stopOpacity={0.02} />
                        </linearGradient>
                        {secondaryDataKey && secondaryStrokeColor && (
                            <linearGradient id={`ov-${String(secondaryDataKey)}`} x1="0" y1="0" x2="0" y2="1">
                                <stop offset="0%" stopColor={secondaryStrokeColor} stopOpacity={0.2} />
                                <stop offset="100%" stopColor={secondaryStrokeColor} stopOpacity={0.02} />
                            </linearGradient>
                        )}
                    </defs>
                    <CartesianGrid strokeDasharray="3 3" stroke="var(--color-brand-main-600)" vertical={false} />
                    <XAxis dataKey="ts" hide />
                    <YAxis
                        domain={domain as any}
                        ticks={unit === '%' ? [0, 25, 50, 75, 100] : undefined}
                        tickFormatter={(v: number) => String(v)}
                        stroke="var(--color-brand-main-400)" strokeWidth={0}
                        fontSize={10} tickLine={false} axisLine={false}
                        width={32} allowDecimals={false}
                    />
                    <Tooltip
                        content={<AggregateChartTooltip formatValue={formatTooltipValue} />}
                        wrapperStyle={{ outline: 'none' }}
                    />
                    <Area
                        type="monotone" dataKey={dataKey}
                        stroke={strokeColor} strokeWidth={1.5}
                        fill={`url(#ov-${String(dataKey)})`}
                        isAnimationActive={false} dot={false}
                        activeDot={{ r: 3, strokeWidth: 1.5, stroke: strokeColor, fill: 'var(--color-brand-main-900)' }}
                    />
                    {secondaryDataKey && secondaryStrokeColor && (
                        <Area
                            type="monotone" dataKey={secondaryDataKey}
                            stroke={secondaryStrokeColor} strokeWidth={1.5}
                            fill={`url(#ov-${String(secondaryDataKey)})`}
                            isAnimationActive={false} dot={false}
                            activeDot={{ r: 3, strokeWidth: 1.5, stroke: secondaryStrokeColor, fill: 'var(--color-brand-main-900)' }}
                        />
                    )}
                </AreaChart>
            </ResponsiveContainer>
            <p className="text-[10px] text-white/30 text-center mt-1">usage</p>
        </div>
    )
}

