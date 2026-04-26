import { useMemo } from 'react'
import { useSandboxInstances, useSandboxOverview } from '@/hooks/deployments/use-sandbox'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useNavigate } from '@tanstack/react-router'
import type { SandboxInstance } from '@/server/sandbox'
import { isSandboxRunning, isSandboxStopped, sandboxStatusLabel } from './lifecycle'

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

function runningSeconds(instances: SandboxInstance[]): number {
    const now = Date.now()
    return instances.filter(isSandboxRunning).reduce((total, inst) => {
        const start = new Date(inst.createdAt || inst.lastUsedAt || '').getTime()
        return Number.isFinite(start) ? total + Math.max(0, Math.floor((now - start) / 1000)) : total
    }, 0)
}

function formatDuration(seconds: number): string {
    if (seconds <= 0) return '0m'
    const hours = Math.floor(seconds / 3600)
    const minutes = Math.floor((seconds % 3600) / 60)
    if (hours > 0) return `${hours}h ${minutes}m`
    return `${Math.max(1, minutes)}m`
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
    const billableSeconds = runningSeconds(instances)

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
                    Docker, Kubernetes, or Firecracker is required to use sandboxes.
                </p>
            </div>
        )
    }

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
    const toneClass =
        tone === 'good'
            ? 'text-green-300'
            : tone === 'warn'
              ? 'text-yellow-300'
              : tone === 'bad'
                ? 'text-red-300'
                : tone === 'quiet'
                  ? 'text-white/70'
                  : 'text-white'
    return (
        <div className="rounded-md border border-brand-main-600 bg-brand-main-800/50 p-3">
            <p className="text-xs text-white/45 mb-1">{label}</p>
            <p className={`text-xl font-semibold truncate ${toneClass}`}>{value}</p>
            {subtitle && <p className="text-[11px] text-white/35 truncate">{subtitle}</p>}
        </div>
    )
}
