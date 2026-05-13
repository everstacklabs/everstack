import { useMemo } from 'react'
import { useSandboxInstances, useSandboxOverview } from '@/hooks/deployments/use-sandbox'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useNavigate } from '@tanstack/react-router'
import type { SandboxInstance } from '@/server/sandbox'
import { isSandboxRunning, isSandboxStopped, sandboxLifecycle, sandboxStatusLabel } from './lifecycle'

const DEFAULT_MEM_MB = 4096
const DEFAULT_DISK_MB = 4096

// A sandbox is *currently* billable only while it's actually running.
// Pending / provisioning / creating / reviving represent work in progress
// over-charge for the gateway's own provisioning latency. Stopped /
// terminated / failed aren't *currently* billable but their *past*
// lifetime cost is still owed; see `instanceLifetimeCost` for the
// always-include sum that powers the "Cost so far" tile.
function isBillable(inst: SandboxInstance): boolean {
    return sandboxLifecycle(inst) === 'running'
}

// instanceBillablePeriod returns the [start, end] window over which this
// sandbox should be charged.
//
// - Running: [createdAt, now] — actively burning compute right now.
// - Stopped / terminated / failed: [createdAt, stoppedAt] — billed for
//   the full duration the VM was holding a node slot before the user
//   tore it down. Without using `stoppedAt`, terminating a sandbox
//   would silently zero its contribution to the "Cost so far" tile —
//   even though the server-side ledger (sandbox_usage_records) has
//   already captured the immutable charge.
// - No usable timestamps: zero window, contributes nothing.
function instanceBillablePeriod(inst: SandboxInstance, nowMs: number): [number, number] | null {
    const startMs = new Date(inst.createdAt || '').getTime()
    if (!Number.isFinite(startMs) || startMs <= 0) return null
    if (isBillable(inst)) {
        return [startMs, nowMs]
    }
    // Sandbox is no longer running — bill up to the moment it stopped.
    // Falls back to lastUsedAt then to createdAt (zero window) when no
    // explicit stop time was recorded.
    const stoppedRaw = inst.stoppedAt || inst.lastUsedAt || inst.createdAt
    const endMs = new Date(stoppedRaw || '').getTime()
    if (!Number.isFinite(endMs) || endMs <= 0) return null
    if (endMs < startMs) return [startMs, startMs]
    return [startMs, endMs]
}

function configNumber(inst: SandboxInstance, key: string): number | undefined {
    const v = inst.config?.[key]
    return typeof v === 'number' && Number.isFinite(v) ? v : undefined
}

function instanceHourlyUsd(inst: SandboxInstance): number {
    const memMb = configNumber(inst, 'memoryMb') ?? configNumber(inst, 'memory_mb') ?? DEFAULT_MEM_MB
    const diskMb = configNumber(inst, 'diskMb') ?? configNumber(inst, 'disk_mb') ?? DEFAULT_DISK_MB
    return (memMb / 1024) * MEM_GB_HOUR_USD + (diskMb / 1024) * DISK_GB_HOUR_USD
}

function formatRelative(value?: string): string {
    if (!value) return 'No activity yet'
    const ts = new Date(value).getTime()
    if (!Number.isFinite(ts)) return 'No activity yet'
    const diff = Date.now() - ts
    if (diff < 60_000) return 'Just now'
    const minutes = Math.floor(diff / 60_000)
    if (minutes < 60) return `${minutes}m ago`
    const hours = Math.floor(minutes / 60)
    if (hours < 24) return `${hours}h ago`
    return `${Math.floor(hours / 24)}d ago`
}

// billableUsage returns two parallel views of the sandbox bill:
//
//     now* — sum over running sandboxes only, using elapsed time from
//     their creation. Drives the "Billable now" tile.
//   - `lifetimeCostUsd` is the cumulative cost across every sandbox
//     listed, terminated or not, computed from each one's actual
//     billable period. Drives the "Cost so far" tile, which previously
//     dropped to $0 the moment a sandbox was terminated — the screen
//     reset and operators reasonably read it as "the bill vanished."
//     This calc instead matches the immutable server-side
//     never rewinds.
function billableUsage(instances: SandboxInstance[]): {
    currentSeconds: number
    currentCount: number
    lifetimeCostUsd: number
} {
    const now = Date.now()
    let currentSeconds = 0
    let currentCount = 0
    let lifetimeCostUsd = 0
    for (const inst of instances) {
        const period = instanceBillablePeriod(inst, now)
        if (!period) continue
        const [startMs, endMs] = period
        const elapsedSec = Math.max(0, Math.floor((endMs - startMs) / 1000))
        lifetimeCostUsd += (elapsedSec / 3600) * instanceHourlyUsd(inst)
        if (isBillable(inst)) {
            currentSeconds += elapsedSec
            currentCount += 1
        }
    }
    return { currentSeconds, currentCount, lifetimeCostUsd }
}

function formatDuration(seconds: number): string {
    if (seconds <= 0) return '0m'
    const hours = Math.floor(seconds / 3600)
    const minutes = Math.floor((seconds % 3600) / 60)
    if (hours > 0) return `${hours}h ${minutes}m`
    return `${Math.max(1, minutes)}m`
}

function formatUsd(usd: number): string {
    if (usd <= 0) return '$0.00'
    if (usd < 0.01) return '<$0.01'
    if (usd < 1) return `$${usd.toFixed(3)}`
    return `$${usd.toFixed(2)}`
}

export function OverviewTab() {
    const { data: overview, isLoading: overviewLoading, error } = useSandboxOverview()
    const { data: instanceData, isLoading: instancesLoading } = useSandboxInstances()
    const navigate = useNavigate({ from: '/deployments/sandboxes/' })

    const instances = instanceData?.instances ?? []
    const running = instances.filter(isSandboxRunning)
    const sleeping = instances.filter(isSandboxStopped)
    const failed = instances.filter((i) => sandboxStatusLabel(i) === 'failed' || i.status === 'failed')
    const capacityUsed = overview?.maxSandboxes ? (running.length / overview.maxSandboxes) * 100 : 0
    const billable = billableUsage(instances)

    const recent = useMemo(
        () =>
            [...instances]
                .sort((a, b) => new Date(b.lastUsedAt || b.createdAt).getTime() - new Date(a.lastUsedAt || a.createdAt).getTime())
                .slice(0, 5),
        [instances],
    )

    if (overviewLoading || instancesLoading) {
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
                <Iconify.Icon icon="heroicons:cube-transparent" className="size-8 text-brand-secondary-400 mb-4" />
                <h3 className="text-base font-medium text-white mb-2">Sandbox not available</h3>
                <p className="text-sm text-white/50 max-w-sm text-center leading-relaxed">
                    Sandbox runtime is not available. Contact your administrator.
                </p>
            </div>
        )
    }

    return (
        <div className="p-4 space-y-5 overflow-y-auto">
            <div className="grid grid-cols-2 lg:grid-cols-5 gap-3">
                <SummaryTile label="Health" value={overview.healthy ? 'Healthy' : 'Needs attention'} tone={overview.healthy ? 'good' : 'bad'} subtitle={overview.healthy ? 'All systems normal' : 'Service degraded'} />
                <SummaryTile label="Running" value={`${running.length}`} subtitle={`${overview.maxSandboxes} capacity`} />
                <SummaryTile label="Sleeping" value={`${sleeping.length}`} subtitle="Snapshot retained, no compute billed" tone="quiet" />
                <SummaryTile
                    label="Billable now"
                    value={formatDuration(billable.currentSeconds)}
                    subtitle={`${billable.currentCount} running sandbox${billable.currentCount === 1 ? '' : 'es'}`}
                    tone={billable.currentSeconds > 0 ? 'warn' : 'quiet'}
                />
                <SummaryTile
                    label="Cost so far"
                    value={formatUsd(billable.lifetimeCostUsd)}
                    subtitle="Across all sandboxes — terminated time stays charged"
                    tone={billable.lifetimeCostUsd > 0 ? 'warn' : 'quiet'}
                />
            </div>

            {(!overview.healthy || capacityUsed >= 80 || failed.length > 0) && (
                <div className="rounded-md border border-brand-secondary-400/40 bg-brand-secondary-400/10 px-4 py-3 text-sm text-brand-secondary-200">
                    {!overview.healthy && <p>Sandbox service is unhealthy. New shells and lifecycle actions may fail.</p>}
                    {capacityUsed >= 80 && <p>Sandbox capacity is almost full. Stop idle sandboxes to free room.</p>}
                    {failed.length > 0 && <p>{failed.length} sandbox{failed.length === 1 ? '' : 'es'} need attention.</p>}
                </div>
            )}

            <div className="rounded-md border border-brand-main-600 bg-brand-main-800/50 p-4 space-y-3">
                <div className="flex items-center justify-between gap-3">
                    <div>
                        <h3 className="text-sm font-medium text-white/85">Capacity</h3>
                        <p className="text-xs text-white/45">{overview.totalInstances} total sandboxes, {running.length} currently running</p>
                    </div>
                    <button
                        onClick={() => navigate({ search: (prev) => ({ ...prev, tab: 'instances' as const }) })}
                        className="inline-flex items-center gap-1.5 rounded border border-brand-main-600 px-2.5 py-1 text-xs text-brand-secondary-300 hover:bg-brand-main-700"
                    >
                        <Iconify.Icon icon="heroicons:server-stack" className="size-3.5" />
                        Manage
                    </button>
                </div>
                <div className="h-2 rounded-full bg-brand-main-700 overflow-hidden">
                    <div
                        className={`h-full ${capacityUsed >= 80 ? 'bg-brand-secondary-300' : 'bg-brand-secondary-500'}`}
                        style={{ width: `${Math.min(100, capacityUsed)}%` }}
                    />
                </div>
                <div className="flex items-center justify-between text-xs text-white/45">
                    <span>{capacityUsed.toFixed(0)}% used</span>
                    <span>{Math.max(0, overview.maxSandboxes - running.length)} slots available</span>
                </div>
            </div>

            <div className="rounded-md border border-brand-main-600 bg-brand-main-800/50 p-4">
                <div className="flex items-center justify-between mb-3">
                    <h3 className="text-sm font-medium text-white/85">Recent activity</h3>
                    <button
                        onClick={() => navigate({ search: (prev) => ({ ...prev, tab: 'events' as const }) })}
                        className="text-xs text-brand-secondary-300 hover:text-brand-secondary-200"
                    >
                        View events
                    </button>
                </div>
                {recent.length === 0 ? (
                    <p className="text-sm text-white/40">Sandboxes will appear here after an agent uses one.</p>
                ) : (
                    <div className="divide-y divide-brand-main-700">
                        {recent.map((inst) => (
                            <div key={inst.id} className="flex items-center justify-between gap-4 py-2">
                                <div className="min-w-0">
                                    <p className="truncate text-sm text-white/80">{inst.name?.trim() || inst.id}</p>
                                    <p className="truncate text-xs text-white/40">{inst.image}</p>
                                </div>
                                <div className="shrink-0 text-right">
                                    <p className="text-xs text-white/60 capitalize">{sandboxStatusLabel(inst)}</p>
                                    <p className="text-xs text-white/35">{formatRelative(inst.lastUsedAt || inst.createdAt)}</p>
                                </div>
                            </div>
                        ))}
                    </div>
                )}
            </div>
        </div>
    )
}

function SummaryTile({
    label,
    value,
    subtitle,
    tone = 'neutral',
}: {
    label: string
    value: string
    subtitle?: string
    tone?: 'neutral' | 'good' | 'warn' | 'bad' | 'quiet'
}) {
    // Status colors stay inside the brand palette so the page reads as one
    // product surface. Distinction is by weight/opacity, not hue.
    const toneClass =
        tone === 'good'
            ? 'text-brand-secondary-300'
            : tone === 'warn'
              ? 'text-brand-secondary-200'
              : tone === 'bad'
                ? 'text-brand-secondary-200 font-bold'
                : tone === 'quiet'
                  ? 'text-white/55'
                  : 'text-white'
    return (
        <div className="rounded-md border border-brand-main-600 bg-brand-main-800/50 p-3">
            <p className="text-xs text-white/45 mb-1">{label}</p>
            <p className={`text-xl font-semibold truncate ${toneClass}`}>{value}</p>
            {subtitle && <p className="text-[11px] text-white/35 truncate">{subtitle}</p>}
        </div>
    )
}
