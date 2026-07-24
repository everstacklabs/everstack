import { useMemo } from 'react'
import {
  useSandboxInstances,
  useSandboxOverview,
} from '@/hooks/deployments/use-sandbox'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useNavigate } from '@tanstack/react-router'
import {
  isSandboxRunning,
  isSandboxStopped,
  sandboxStatusLabel,
} from './lifecycle'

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

function formatDuration(seconds: number): string {
  if (seconds <= 0) return '0s'
  if (seconds < 60) return `${Math.floor(seconds)}s`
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
  const {
    data: overview,
    isLoading: overviewLoading,
    error,
  } = useSandboxOverview()
  const { data: instanceData, isLoading: instancesLoading } =
    useSandboxInstances()
  const navigate = useNavigate({ from: '/deployments/sandboxes/' })

  const instances = instanceData?.instances ?? []
  const running = instances.filter(isSandboxRunning)
  const sleeping = instances.filter(isSandboxStopped)
  const failed = instances.filter(
    (i) => sandboxStatusLabel(i) === 'failed' || i.status === 'failed',
  )
  const maxSandboxes = overview?.maxSandboxes ?? 0
  const hasFiniteCapacity = maxSandboxes > 0
  const capacityUsed = hasFiniteCapacity
    ? (running.length / maxSandboxes) * 100
    : 0
  const lifetimeCostUsd = overview?.lifetimeCostUsd ?? 0

  const recent = useMemo(
    () =>
      [...instances]
        .sort(
          (a, b) =>
            new Date(b.lastUsedAt || b.createdAt).getTime() -
            new Date(a.lastUsedAt || a.createdAt).getTime(),
        )
        .slice(0, 5),
    [instances],
  )

  if (overviewLoading || instancesLoading) {
    return (
      <div className="flex-1 flex items-center justify-center text-white/70 light:text-black/70">
        <Loader loaderText="Loading sandbox overview..." />
      </div>
    )
  }

  if (error) {
    return (
      <div className="flex-1 flex items-center justify-center text-red-400 light:text-red-600">
        Error loading overview: {error.message}
      </div>
    )
  }

  if (!overview) {
    return (
      <div className="flex-1 flex flex-col items-center justify-center pb-24">
        <Iconify.Icon
          icon="heroicons:cube-transparent"
          className="size-8 text-brand-secondary-400 mb-4"
        />
        <h3 className="text-base font-medium text-white light:text-brand-main-50 mb-2">
          Sandbox not available
        </h3>
        <p className="text-sm text-white/50 light:text-black/50 max-w-sm text-center leading-relaxed">
          Sandbox runtime is not available. Contact your administrator.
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
            ? 'text-white/55 light:text-black/55'
            : 'text-white light:text-brand-main-50'
  return (
    <div className="rounded-md border border-brand-main-600 bg-brand-main-800/50 p-3">
      <p className="text-xs text-white/45 light:text-black/45 mb-1">{label}</p>
      <p className={`text-xl font-semibold truncate ${toneClass}`}>{value}</p>
      {subtitle && (
        <p className="text-[11px] text-white/35 light:text-black/35 truncate">
          {subtitle}
        </p>
      )}
    </div>
  )
}
